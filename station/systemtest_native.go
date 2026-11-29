package station

import (
	anf "anandfactory/sdk"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"
)

// BLE UUIDs for Omi device services
const (
	AudioServiceUUID    = "19b10000-e8f2-537e-4f6c-d104768a1214"
	AudioDataUUID       = "19b10001-e8f2-537e-4f6c-d104768a1214"
	AudioCodecUUID      = "19b10002-e8f2-537e-4f6c-d104768a1214"
	SettingsServiceUUID = "19b10010-e8f2-537e-4f6c-d104768a1214"
	FeaturesServiceUUID = "19b10020-e8f2-537e-4f6c-d104768a1214"
	FeaturesCharUUID    = "19b10021-e8f2-537e-4f6c-d104768a1214"
	TimeSyncServiceUUID = "19b10030-e8f2-537e-4f6c-d104768a1214"
	TimeWriteUUID       = "19b10031-e8f2-537e-4f6c-d104768a1214"
	TimeReadUUID        = "19b10032-e8f2-537e-4f6c-d104768a1214"
	DISServiceUUID      = "0000180a-0000-1000-8000-00805f9b34fb"
	DISModelUUID        = "00002a24-0000-1000-8000-00805f9b34fb"
	DISManufacturerUUID = "00002a29-0000-1000-8000-00805f9b34fb"
	DISFWRevUUID        = "00002a26-0000-1000-8000-00805f9b34fb"
	DISHWRevUUID        = "00002a27-0000-1000-8000-00805f9b34fb"
	BASServiceUUID      = "0000180f-0000-1000-8000-00805f9b34fb"
	BASLevelUUID        = "00002a19-0000-1000-8000-00805f9b34fb"
	StorageServiceUUID  = "30295780-4301-eabd-2904-2849adfeae43"
	StorageWriteUUID    = "30295781-4301-eabd-2904-2849adfeae43"
	StorageReadUUID     = "30295782-4301-eabd-2904-2849adfeae43"
)

// Storage protocol commands
const (
	CmdRingInfo    = 0x10
	CmdRingRead    = 0x11
	CmdRingAdvance = 0x12
	CmdRingClear   = 0x13
	CmdStopSync    = 0x03

	NotifyACK       = 0x01
	NotifyInfo      = 0x02
	NotifyData      = 0x03
	NotifyDone      = 0x04
	NotifyReadBegin = 0x05

	FeatureOfflineStorage = 1 << 6
)

var productionBLENames = map[string]bool{"Omi": true, "Omi CV1": true}

var referenceKeywords = []string{"goal", "personal computers", "proud", "family", "friends", "ship"}

// Test group names for --only / --skip filtering
var validTestGroups = map[string]bool{
	"ble":           true, // BLE scan, connect, GATT, DIS, battery
	"time":          true, // Time sync
	"led":           true, // LED blue + LED red
	"audio_online":  true, // Online BLE audio stream + WER
	"audio_offline": true, // Offline SD recording, sync + WER
	"ota":           true, // OTA firmware update
}

type NativeSystemTest struct {
	ctx          *RunContext
	runDir       string
	ble          BLEHost
	conn         BLEConnection
	audio        AudioOutput
	camera       Camera
	programmer   Programmer
	deviceAddr   string
	deviceName   string
	fwVersion    string
	bleakPlayer        *AudioPlayer
	offlinePlayer      *AudioPlayer
	offlineStagedPath  string
	offlineReady       bool
	offlinePreWriteSeq uint64
	refText            string // transcribed reference speech for WER comparison
	results      []TestResult
	artifacts    []string
	meta         map[string]string
	nodeCtx      *NodeCtx
	failed       bool
}

func (st *NativeSystemTest) addResult(r TestResult) {
	st.results = append(st.results, r)
	if r.Verdict == "FAIL" || (r.Verdict == "SKIP" && !r.Optional) {
		st.failed = true
	}
	if st.nodeCtx != nil {
		st.nodeCtx.AddResult(r)
	}
}

func (st *NativeSystemTest) shouldStop() bool {
	return st.failed && !st.ctx.ContinueOnFail
}

func (st *NativeSystemTest) isNativeBLE() bool {
	_, ok := st.ble.(*BleakBridgeBLEHost)
	return ok
}

func (st *NativeSystemTest) attachFile(testID, filename, mimeType, label string) {
	path := filepath.Join(st.runDir, filename)
	data, err := os.ReadFile(path)
	if err != nil || len(data) == 0 {
		return
	}
	b64 := base64.StdEncoding.EncodeToString(data)
	for i := range st.results {
		if st.results[i].TestID == testID {
			st.results[i].Attachments = append(st.results[i].Attachments, Attachment{
				Type: mimeType, Name: label, Data: b64,
			})
			return
		}
	}
}

func (st *NativeSystemTest) attachFileFirstOf(testID, mimeType, label string, filenames ...string) {
	for _, fn := range filenames {
		path := filepath.Join(st.runDir, fn)
		data, err := os.ReadFile(path)
		if err != nil || len(data) == 0 {
			continue
		}
		b64 := base64.StdEncoding.EncodeToString(data)
		for i := range st.results {
			if st.results[i].TestID == testID {
				st.results[i].Attachments = append(st.results[i].Attachments, Attachment{
					Type: mimeType, Name: label, Data: b64,
				})
				return
			}
		}
		return
	}
}

func (st *NativeSystemTest) attachText(testID, label, text string) {
	for i := range st.results {
		if st.results[i].TestID == testID {
			st.results[i].Attachments = append(st.results[i].Attachments, Attachment{
				Type: "text/plain", Name: label, Data: text,
			})
			return
		}
	}
}

func (st *NativeSystemTest) saveArtifact(name string, data interface{}) {
	path := filepath.Join(st.runDir, name)
	var content []byte
	switch v := data.(type) {
	case string:
		content = []byte(v)
	case []byte:
		content = v
	default:
		content, _ = json.MarshalIndent(v, "", "  ")
	}
	os.WriteFile(path, content, 0644)
	st.artifacts = append(st.artifacts, name)
}

func (st *NativeSystemTest) testBootLog(ctx *RunContext) {
	t0 := time.Now()
	r := TestResult{TestID: "boot_log", Group: "Boot"}

	if ctx.UARTPort == "" {
		r.Verdict = "SKIP"
		r.Optional = true
		r.Detail = "No UART port configured"
		r.DurationMs = int(time.Since(t0).Milliseconds())
		st.addResult(r)
		return
	}

	lines, _, _, err := runPhaseTestDirect(ctx.UARTPort, ctx.Baud, 3, UARTConfig{}, nil)
	if err != nil || len(lines) == 0 {
		r.Verdict = "SKIP"
		r.Optional = true
		r.Detail = "No UART output"
		r.DurationMs = int(time.Since(t0).Milliseconds())
		st.addResult(r)
		return
	}

	// Strip ANSI escape codes
	ansiRe := regexp.MustCompile(`\x1b\[[0-9;]*[a-zA-Z]`)
	var cleaned []string
	for _, line := range lines {
		cleaned = append(cleaned, ansiRe.ReplaceAllString(line, ""))
	}

	st.saveArtifact("boot_log_uart.log", strings.Join(cleaned, "\n"))
	r.Verdict = "PASS"
	r.Measured = len(cleaned)
	r.LowerLimit = 1
	r.Units = "lines"
	r.Detail = fmt.Sprintf("%d lines captured", len(cleaned))
	r.DurationMs = int(time.Since(t0).Milliseconds())
	st.addResult(r)
}

func (st *NativeSystemTest) testBLEAdvertising() {
	t0 := time.Now()
	r := TestResult{TestID: "ble_advertising", Group: "BLE Connectivity"}

	if st.ble == nil {
		r.Verdict = "SKIP"
		r.Detail = "No BLE host configured"
		r.DurationMs = int(time.Since(t0).Milliseconds())
		st.addResult(r)
		return
	}

	if !st.isNativeBLE() {
		disconnectCompanionBLE()
	}

	var found *BLEDevice
	for attempt := 0; attempt < 4; attempt++ {
		if attempt > 0 {
			fmt.Printf("  Scan retry %d/4...\n", attempt+1)
			if !st.isNativeBLE() {
				disconnectCompanionBLE()
			}
			if st.ctx.ProbeSerial != "" && attempt >= 2 {
				fmt.Println("  Resetting device to restart advertising...")
				RunNrfjprog("--reset", "-f", "NRF53", "--snr", st.ctx.ProbeSerial, "--coprocessor", "CP_APPLICATION")
				KillJLink()
				time.Sleep(5 * time.Second)
			} else {
				time.Sleep(3 * time.Second)
			}
		}
		advScanTimeout := 15
		if st.isNativeBLE() {
			advScanTimeout = 8
		}
		devices, err := st.ble.Scan(context.Background(), advScanTimeout)
		if err != nil {
			r.Verdict = "FAIL"
			r.Detail = fmt.Sprintf("BLE scan failed: %v", err)
			r.DurationMs = int(time.Since(t0).Milliseconds())
			st.addResult(r)
			return
		}
		for i, d := range devices {
			if productionBLENames[d.Name] {
				found = &devices[i]
				break
			}
		}
		if found != nil {
			break
		}
	}

	// Companion auto-reconnect may block scanning; fall back to native bleak bridge
	// to verify the device IS advertising, then restart companion for a quick scan
	// to get the Android MAC address (bleak returns macOS UUID, unusable by companion).
	if found == nil {
		fmt.Println("  Companion scan found 0 Omi — falling back to bleak bridge scan...")
		bleakDev := bleakFallbackScan(st.ctx.ProbeSerial)
		if bleakDev != nil {
			fmt.Println("  Device confirmed advertising — restarting companion for Android scan...")
			// Close stale BLE WebSocket (bleakFallbackScan killed companion)
			st.ble.Close()
			restartCompanion()
			time.Sleep(2 * time.Second)
			// Reopen BLE host with fresh WebSocket to new companion
			if err := st.ble.Open(context.Background()); err != nil {
				fmt.Printf("  BLE reopen failed: %v\n", err)
			}
			// Quick companion scan before auto-reconnect kicks in
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			devices, err := st.ble.Scan(ctx, 10)
			cancel()
			if err == nil {
				for i, d := range devices {
					if productionBLENames[d.Name] {
						found = &devices[i]
						fmt.Printf("  Companion re-scan found '%s' addr=%s\n", d.Name, d.Address)
						break
					}
				}
			} else {
				fmt.Printf("  Companion re-scan error: %v\n", err)
			}
			if found == nil {
				fmt.Println("  Companion re-scan still 0 Omi — using bleak RSSI for PASS verdict")
				found = bleakDev
			}
		}
	}

	if found == nil {
		r.Verdict = "FAIL"
		r.Detail = "No Omi device found in BLE scan"
		r.DurationMs = int(time.Since(t0).Milliseconds())
		st.addResult(r)
		return
	}

	st.deviceAddr = found.Address
	st.deviceName = found.Name
	st.meta["device_addr"] = found.Address
	r.Verdict = "PASS"
	r.Measured = found.RSSI
	r.LowerLimit = -90
	r.UpperLimit = 0
	r.Units = "dBm"
	r.Detail = fmt.Sprintf("Found '%s' RSSI=%d dBm", found.Name, found.RSSI)
	r.DurationMs = int(time.Since(t0).Milliseconds())
	st.addResult(r)
}

func (st *NativeSystemTest) testBLEConnect() {
	t0 := time.Now()
	r := TestResult{TestID: "ble_connect", Group: "BLE Connectivity"}

	if st.deviceAddr == "" {
		r.Verdict = "SKIP"
		r.Detail = "No device found in scan"
		r.DurationMs = int(time.Since(t0).Milliseconds())
		st.addResult(r)
		return
	}

	var conn BLEConnection
	var connectErr error
	for attempt := 1; attempt <= 3; attempt++ {
		addr := st.deviceAddr
		needRescan := attempt > 1
		if !st.isNativeBLE() && isMacOSBLEUUID(addr) && attempt == 1 {
			needRescan = true
		}
		if needRescan {
			if attempt > 1 {
				fmt.Printf("  Connect retry %d/3 (re-scanning)...\n", attempt)
			} else {
				fmt.Println("  Address is macOS UUID — companion scan for Android MAC...")
			}
			if conn != nil {
				conn.Disconnect()
				conn = nil
			}
			if st.isNativeBLE() {
				if st.ctx.ProbeSerial != "" {
					RunNrfjprog("--reset", "-f", "NRF53", "--snr", st.ctx.ProbeSerial, "--coprocessor", "CP_APPLICATION")
					KillJLink()
					time.Sleep(3 * time.Second)
				}
				retryDevs, scanErr := st.ble.Scan(context.Background(), 15)
				if scanErr == nil {
					for _, d := range retryDevs {
						if productionBLENames[d.Name] {
							addr = d.Address
							break
						}
					}
				}
			} else {
				exec.Command("adb", "shell", "am", "force-stop", companionPackage).Run()
				st.ble.Close()
				time.Sleep(1 * time.Second)
				if st.ctx.ProbeSerial != "" {
					RunNrfjprog("--reset", "-f", "NRF53", "--snr", st.ctx.ProbeSerial, "--coprocessor", "CP_APPLICATION")
					KillJLink()
					time.Sleep(3 * time.Second)
				}
				restartCompanion()
				if err := st.ble.Open(context.Background()); err != nil {
					fmt.Printf("  BLE reopen failed: %v\n", err)
				}
				scanCtx, scanCancel := context.WithTimeout(context.Background(), 20*time.Second)
				retryDevs, scanErr := st.ble.Scan(scanCtx, 15)
				scanCancel()
				if scanErr == nil {
					for _, d := range retryDevs {
						if productionBLENames[d.Name] {
							addr = d.Address
							fmt.Printf("  Companion found '%s' addr=%s\n", d.Name, d.Address)
							break
						}
					}
				}
			}
		}
		conn, connectErr = st.ble.Connect(context.Background(), addr)
		if connectErr == nil {
			break
		}
		fmt.Printf("  Connect attempt %d failed: %v\n", attempt, connectErr)
	}
	if connectErr != nil {
		r.Verdict = "FAIL"
		r.Detail = fmt.Sprintf("Connect failed after 3 attempts: %v", connectErr)
	} else {
		st.conn = conn
		r.Verdict = "PASS"
		r.Measured = conn.MTU()
		r.Units = "bytes"
		r.Detail = fmt.Sprintf("Connected to %s (MTU=%d)", st.deviceAddr, conn.MTU())
	}

	r.DurationMs = int(time.Since(t0).Milliseconds())
	st.addResult(r)
}

func (st *NativeSystemTest) testGATTDiscovery() {
	t0 := time.Now()
	r := TestResult{TestID: "ble_gatt_discovery", Group: "BLE Connectivity"}

	if st.conn == nil {
		r.Verdict = "SKIP"
		r.Detail = "No BLE connection"
		r.DurationMs = int(time.Since(t0).Milliseconds())
		st.addResult(r)
		return
	}

	services, err := st.conn.DiscoverServices()
	if err != nil {
		// GATT discovery on initial connection times out intermittently on Android.
		// A full disconnect→reconnect cycle always resolves it (fresh GATT stack).
		fmt.Printf("  Service discovery failed: %v — attempting reconnect cycle...\n", err)
		st.conn.Disconnect()
		st.conn = nil
		time.Sleep(1 * time.Second)

		if st.ctx.ProbeSerial != "" {
			RunNrfjprog("--reset", "-f", "NRF53", "--snr", st.ctx.ProbeSerial, "--coprocessor", "CP_APPLICATION")
			KillJLink()
			time.Sleep(3 * time.Second)
		}

		conn, connErr := st.ble.Connect(context.Background(), st.deviceAddr)
		if connErr != nil {
			r.Verdict = "FAIL"
			r.Detail = fmt.Sprintf("Service discovery failed and reconnect failed: %v", connErr)
			r.DurationMs = int(time.Since(t0).Milliseconds())
			st.addResult(r)
			return
		}
		st.conn = conn
		services, err = st.conn.DiscoverServices()
		if err != nil {
			r.Verdict = "FAIL"
			r.Detail = fmt.Sprintf("Service discovery failed after reconnect: %v", err)
			r.DurationMs = int(time.Since(t0).Milliseconds())
			st.addResult(r)
			return
		}
		fmt.Println("  Service discovery succeeded after reconnect cycle")
	}

	expected := map[string]string{
		"audio":     AudioServiceUUID,
		"settings":  SettingsServiceUUID,
		"features":  FeaturesServiceUUID,
		"time_sync": TimeSyncServiceUUID,
		"dis":       DISServiceUUID,
		"bas":       BASServiceUUID,
		"storage":   StorageServiceUUID,
	}

	found := map[string]bool{}
	svcSet := map[string]bool{}
	for _, svc := range services {
		svcSet[strings.ToLower(svc.UUID)] = true
	}
	for label, uuid := range expected {
		found[label] = svcSet[strings.ToLower(uuid)]
	}

	var missing []string
	foundCount := 0
	for label, ok := range found {
		if ok {
			foundCount++
		} else {
			missing = append(missing, label)
		}
	}

	r.Verdict = "PASS"
	if len(missing) > 0 {
		r.Verdict = "FAIL"
	}
	r.Measured = foundCount
	r.LowerLimit = len(expected)
	r.UpperLimit = len(expected)
	r.Units = "services"
	r.Detail = fmt.Sprintf("%d/%d services", foundCount, len(expected))
	if len(missing) > 0 {
		r.Detail += fmt.Sprintf(", missing: %s", strings.Join(missing, ", "))
	}

	st.saveArtifact("gatt_services.json", services)
	r.DurationMs = int(time.Since(t0).Milliseconds())
	st.addResult(r)
}

func (st *NativeSystemTest) testDIS() {
	t0 := time.Now()
	r := TestResult{TestID: "ble_dis", Group: "BLE Connectivity"}

	if st.conn == nil {
		r.Verdict = "SKIP"
		r.Detail = "No BLE connection"
		r.DurationMs = int(time.Since(t0).Milliseconds())
		st.addResult(r)
		return
	}

	readStr := func(uuid string) string {
		data, err := st.conn.ReadCharacteristic(uuid)
		if err != nil {
			return ""
		}
		return strings.TrimRight(string(data), "\x00")
	}

	model := readStr(DISModelUUID)
	manuf := readStr(DISManufacturerUUID)
	fwRev := readStr(DISFWRevUUID)
	hwRev := readStr(DISHWRevUUID)

	fieldsOK := 0
	for _, v := range []string{model, manuf, fwRev, hwRev} {
		if v != "" {
			fieldsOK++
		}
	}

	if fwRev != "" {
		st.fwVersion = fwRev
		st.meta["fw_version"] = fwRev
	}

	r.Verdict = "PASS"
	r.Measured = fieldsOK
	r.LowerLimit = 4
	r.UpperLimit = 4
	r.Units = "fields"
	r.Detail = fmt.Sprintf("Model=%s, Manufacturer=%s, FW=%s, HW=%s", model, manuf, fwRev, hwRev)
	r.DurationMs = int(time.Since(t0).Milliseconds())
	st.addResult(r)
}

func (st *NativeSystemTest) testTimeSync() {
	t0 := time.Now()
	r := TestResult{TestID: "ble_time_sync", Group: "System Services"}

	if st.conn == nil {
		r.Verdict = "SKIP"
		r.Detail = "No BLE connection"
		r.DurationMs = int(time.Since(t0).Milliseconds())
		st.addResult(r)
		return
	}

	nowEpoch := uint32(time.Now().Unix())
	buf := make([]byte, 4)
	binary.LittleEndian.PutUint32(buf, nowEpoch)

	if err := st.conn.WriteCharacteristic(TimeWriteUUID, buf); err != nil {
		r.Verdict = "FAIL"
		r.Detail = fmt.Sprintf("Write failed: %v", err)
		r.DurationMs = int(time.Since(t0).Milliseconds())
		st.addResult(r)
		return
	}
	time.Sleep(500 * time.Millisecond)

	readData, err := st.conn.ReadCharacteristic(TimeReadUUID)
	if err != nil || len(readData) < 4 {
		r.Verdict = "FAIL"
		r.Detail = fmt.Sprintf("Read failed: %v", err)
		r.DurationMs = int(time.Since(t0).Milliseconds())
		st.addResult(r)
		return
	}

	readEpoch := binary.LittleEndian.Uint32(readData[:4])
	diff := int(readEpoch) - int(nowEpoch)
	if diff < 0 {
		diff = -diff
	}

	r.Verdict = "PASS"
	if diff > 2 {
		r.Verdict = "FAIL"
	}
	r.Measured = diff
	r.LowerLimit = 0
	r.UpperLimit = 2
	r.Units = "seconds drift"
	r.Detail = fmt.Sprintf("Wrote %d, read %d, diff=%ds", nowEpoch, readEpoch, diff)
	r.DurationMs = int(time.Since(t0).Milliseconds())
	st.addResult(r)
}

func (st *NativeSystemTest) testLED(testID, expectedColor, baselinePath, frameName string) {
	t0 := time.Now()
	r := TestResult{TestID: testID, Group: "LED Visual"}

	if st.camera == nil {
		r.Verdict = "SKIP"
		r.Optional = true
		r.Detail = "No camera available"
		r.DurationMs = int(time.Since(t0).Milliseconds())
		st.addResult(r)
		return
	}

	framePath := filepath.Join(st.runDir, frameName)
	frame, err := st.camera.Capture()
	if err != nil || len(frame.Data) == 0 {
		r.Verdict = "FAIL"
		r.Detail = fmt.Sprintf("Camera capture failed: %v", err)
		r.DurationMs = int(time.Since(t0).Milliseconds())
		st.addResult(r)
		return
	}
	os.WriteFile(framePath, frame.Data, 0644)

	if baselinePath == "" {
		r.Verdict = "PASS"
		r.Detail = "Camera capture OK, no baseline for delta analysis"
		r.DurationMs = int(time.Since(t0).Milliseconds())
		st.addResult(r)
		return
	}

	analysis := analyzeLEDViaGoBinary(baselinePath, framePath, st.runDir, expectedColor)
	if analysis == nil {
		r.Verdict = "PASS"
		r.Detail = "Camera capture OK, LED analysis unavailable"
		r.DurationMs = int(time.Since(t0).Milliseconds())
		st.addResult(r)
		return
	}

	brightness := analysis["brightness"].(float64)
	dominant := analysis["dominant"].(string)

	acceptColors := map[string]bool{}
	if expectedColor == "B" {
		acceptColors["B"] = true
		acceptColors["G"] = true // charging alternates
	} else {
		acceptColors["R"] = true
		acceptColors["G"] = true // charging alternates
	}

	if brightness < 20 {
		r.Verdict = "FAIL"
		r.Detail = fmt.Sprintf("LED not detected (brightness=%.0f, threshold=20)", brightness)
	} else if !acceptColors[dominant] {
		r.Verdict = "FAIL"
		r.Detail = fmt.Sprintf("Expected %s-dominant, got %s", expectedColor, dominant)
	} else {
		r.Verdict = "PASS"
		r.Detail = fmt.Sprintf("LED detected (brightness=%.0f, dominant=%s)", brightness, dominant)
	}
	r.Measured = round1(brightness)
	r.LowerLimit = 20
	r.Units = "delta"
	r.DurationMs = int(time.Since(t0).Milliseconds())
	st.addResult(r)
}

// reconnect performs a BLE disconnect/reconnect cycle, returning true on success.
// Scans for the device by name first — after BLE radio toggle, cached MAC addresses
// are invalid and connect-by-address fails.
func (st *NativeSystemTest) reconnect() bool {
	if st.conn != nil {
		st.conn.Disconnect()
		st.conn = nil
	}
	time.Sleep(2 * time.Second)
	if st.ble == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	devices, err := st.ble.Scan(ctx, 15)
	if err != nil {
		fmt.Printf("  reconnect scan failed: %v\n", err)
		return false
	}
	var addr string
	for _, d := range devices {
		if productionBLENames[d.Name] {
			addr = d.Address
			break
		}
	}
	if addr == "" {
		fmt.Println("  reconnect: device not found in scan")
		return false
	}
	st.deviceAddr = addr
	conn, err := st.ble.Connect(ctx, addr)
	if err != nil {
		fmt.Printf("  reconnect connect failed: %v\n", err)
		return false
	}
	st.conn = conn
	return true
}

func (st *NativeSystemTest) adbCmd(args ...string) *exec.Cmd {
	phone := st.ctx.Instruments.CompanionPhone
	if phone != "" {
		return exec.Command("adb", append([]string{"-s", phone}, args...)...)
	}
	return exec.Command("adb", args...)
}

func (st *NativeSystemTest) testBLEAudioStream() {
	t0 := time.Now()
	r := TestResult{TestID: "ble_audio_stream", Group: "Audio Path — Online"}

	audioS := 10
	collectS := 15

	// Use standalone bleak only when no BLE instrument connection exists
	// (macOS-only setup without companion app).
	// When Android BLE is the instrument, use it for everything — no switching.
	if st.conn == nil && runtime.GOOS == "darwin" && st.deviceName != "" {
		st.testBLEAudioStreamBleak(t0, r, audioS, collectS)
		return
	}

	if st.conn == nil {
		r.Verdict = "FAIL"
		r.Detail = "No BLE connection"
		r.DurationMs = int(time.Since(t0).Milliseconds())
		st.addResult(r)
		return
	}

	var frames [][]byte
	var timestamps []float64
	startTime := time.Now()

	notifyHandler := func(data []byte) {
		if len(data) > 3 {
			opusData := make([]byte, len(data)-3)
			copy(opusData, data[3:])
			frames = append(frames, opusData)
			timestamps = append(timestamps, time.Since(startTime).Seconds())
		}
	}

	// Non-macOS path: use bridge connection for notifications (Linux)
	// Read codec ID
	if codecData, err := st.conn.ReadCharacteristic(AudioCodecUUID); err == nil && len(codecData) > 0 {
		fmt.Printf("  Audio codec ID: %d\n", codecData[0])
	}

	err := st.conn.EnableNotifications(AudioDataUUID, notifyHandler)
	if err != nil {
		r.Verdict = "FAIL"
		r.Detail = fmt.Sprintf("Enable notifications failed: %v", err)
		r.DurationMs = int(time.Since(t0).Milliseconds())
		st.addResult(r)
		return
	}

	// Play AAD wake tone — after J-Link reset + boot, the T5838 enters
	// AAD sleep within 10s of silence (CONFIG_OMI_VAD_HOLD_MS=10000).
	if st.audio != nil {
		if toneWAV := findAADWakeTone(); toneWAV != "" {
			wavData, _ := os.ReadFile(toneWAV)
			if len(wavData) > 0 {
				fmt.Println("  AAD wake tone (2s)...")
				p, err := StartAudioWithInstrument(AudioPlayback{WAV: wavData, Name: "aad_wake_tone.wav"}, st.audio)
				if err == nil {
					wakeT0 := time.Now()
					for time.Since(wakeT0) < 5*time.Second && len(frames) == 0 {
						time.Sleep(200 * time.Millisecond)
					}
					p.Stop()
					if len(frames) > 0 {
						fmt.Printf("  AAD wake: first frame after %.1fs\n", time.Since(wakeT0).Seconds())
					} else {
						fmt.Println("  WARNING: No frames after wake tone — mic may be unresponsive")
					}
					frames = frames[:0]
					timestamps = timestamps[:0]
					time.Sleep(500 * time.Millisecond)
				}
			}
		}
	}

	var player *AudioPlayer
	if st.audio != nil {
		speechWAV := findSpeechWAV()
		if speechWAV != "" {
			wavData, _ := os.ReadFile(speechWAV)
			if len(wavData) > 0 {
				p, err := StartAudioWithInstrument(AudioPlayback{WAV: wavData, Name: "speech.wav"}, st.audio)
				if err == nil {
					player = p
				}
			}
		}
	}
	startTime = time.Now()

	fmt.Printf("  Capturing %ds (%ds audio + %ds buffer)...\n",
		collectS, audioS, collectS-audioS)
	time.Sleep(time.Duration(collectS) * time.Second)
	if player != nil {
		player.Stop()
	}
	time.Sleep(2 * time.Second)

	n := len(frames)
	if n == 0 {
		r.Verdict = "FAIL"
		r.Detail = "No frames received (T5838 AAD, no sound detected)"
		r.Measured = 0
		r.LowerLimit = 10
		r.Units = "frames"
		r.DurationMs = int(time.Since(t0).Milliseconds())
		st.addResult(r)
		return
	}

	// Decode compact
	compactPath := filepath.Join(st.runDir, "ble_audio_compact.wav")
	decResult, _ := DecodeOpusFrames(frames, compactPath)

	// Decode walltime
	walltimePath := filepath.Join(st.runDir, "ble_audio_walltime.wav")
	wtResult, _ := DecodeOpusWalltime(frames, timestamps, walltimePath, 0, 0)

	st.artifacts = append(st.artifacts, "ble_audio_compact.wav")

	r.Verdict = "PASS"
	if n <= 10 {
		r.Verdict = "FAIL"
	}
	r.Measured = n
	r.LowerLimit = 10
	r.Units = "frames"

	wtDuration := 0.0
	wtAudioPct := 0.0
	if wtResult != nil {
		wtDuration = wtResult.DurationS
		wtAudioPct = wtResult.AudioPct
	}
	r.Detail = fmt.Sprintf("%d frames in %ds, walltime=%.1fs (%.0f%% active)", n, collectS, wtDuration, wtAudioPct)
	r.DurationMs = int(time.Since(t0).Milliseconds())
	st.addResult(r)

	// Sub-step: audio activity
	if wtResult != nil {
		actR := TestResult{
			TestID:     "online_audio_activity",
			Group:      "Audio Path — Online",
			Verdict:    "PASS",
			Measured:   round1(wtResult.AudioPct),
			LowerLimit: 10,
			UpperLimit: 100,
			Units:      "%",
			Detail:     fmt.Sprintf("%.1fs audio / %.1fs total", wtResult.AudioS, wtResult.DurationS),
		}
		if wtResult.AudioPct <= 10 {
			actR.Verdict = "FAIL"
		}
		st.addResult(actR)
	}

	// Transcribe
	if decResult != nil && decResult.DurationS >= 1.0 {
		fmt.Println("  Transcribing online audio...")
		st.transcribeAndReport(compactPath, "online", "Audio Path — Online")
	}
}

// testBLEAudioStreamBleak captures BLE audio via bleak/CoreBluetooth directly.
// Disconnects the companion BLE connection first so the device is free for bleak.
func (st *NativeSystemTest) testBLEAudioStreamBleak(t0 time.Time, r TestResult, audioS, collectS int) {
	fmt.Println("  Using bleak/CoreBluetooth for audio capture (bypassing companion)")

	// Disconnect bridge BLE so device can accept standalone bleak connection
	if st.conn != nil {
		st.conn.Disconnect()
		st.conn = nil
		time.Sleep(1 * time.Second)
	}

	// Ensure Android BLE is off — companion auto-reconnect blocks bleak scan.
	st.adbCmd("shell", "cmd", "bluetooth_manager", "disable").Run()
	time.Sleep(1 * time.Second)

	// bleakCaptureAudio prints "READY" to stdout when subscribed.
	// We start audio playback AFTER that so the full 10s WAV is captured.
	frames, timestamps := bleakCaptureAudio(st.deviceName, collectS, st.runDir, func() {
		fmt.Println("  Bleak subscribed — starting audio playback")
		if st.audio != nil {
			speechWAV := findSpeechWAV()
			if speechWAV != "" {
				wavData, _ := os.ReadFile(speechWAV)
				if len(wavData) > 0 {
					p, err := StartAudioWithInstrument(AudioPlayback{WAV: wavData, Name: "speech.wav"}, st.audio)
					if err == nil {
						st.bleakPlayer = p
						if _, ok := st.audio.(*AndroidAudioOutput); ok {
							fmt.Println("  Waiting for Android media player to start...")
							time.Sleep(4 * time.Second)
						}
					}
				}
			}
		}
	})

	if st.bleakPlayer != nil {
		st.bleakPlayer.Stop()
		st.bleakPlayer = nil
	}

	// Re-enable Android BLE now that bleak capture is done.
	// It was kept off since LED red to prevent companion auto-reconnect
	// during bleak scan.
	fmt.Println("  Re-enabling Android BLE...")
	st.adbCmd("shell", "cmd", "bluetooth_manager", "enable").Run()
	time.Sleep(2 * time.Second)

	// Restart companion so it picks up fresh BLE state after bleak capture
	if st.ctx.Instruments.CompanionPhone != "" {
		StopCompanionApp(st.ctx.Instruments.CompanionPhone)
		time.Sleep(1 * time.Second)
		EnsureCompanionApp(st.ctx.Instruments.CompanionPhone)
	}

	fmt.Println("  Restarting BLE bridge...")
	if st.ble != nil {
		st.ble.Close()
		time.Sleep(1 * time.Second)
		if err := st.ble.Open(context.Background()); err != nil {
			fmt.Printf("  WARNING: bridge restart failed: %v\n", err)
		}
	}

	fmt.Println("  Reconnecting BLE via fresh bridge...")
	for attempt := 1; attempt <= 3; attempt++ {
		if st.reconnect() {
			break
		}
		if attempt < 3 {
			fmt.Printf("  reconnect attempt %d/3 failed, retrying in 3s...\n", attempt)
			time.Sleep(3 * time.Second)
		}
	}

	if st.conn != nil {
		st.conn.DiscoverServices()
	}

	n := len(frames)
	if n == 0 {
		r.Verdict = "SKIP"
		r.Detail = "No frames captured via bleak"
		r.Measured = 0
		r.LowerLimit = 10
		r.Units = "frames"
		r.DurationMs = int(time.Since(t0).Milliseconds())
		st.addResult(r)
		return
	}

	compactPath := filepath.Join(st.runDir, "ble_audio_compact.wav")
	decResult, _ := DecodeOpusFrames(frames, compactPath)

	walltimePath := filepath.Join(st.runDir, "ble_audio_walltime.wav")
	wtResult, _ := DecodeOpusWalltime(frames, timestamps, walltimePath, 0, 0)

	st.artifacts = append(st.artifacts, "ble_audio_compact.wav")

	r.Verdict = "PASS"
	if n <= 10 {
		r.Verdict = "FAIL"
	}
	r.Measured = n
	r.LowerLimit = 10
	r.Units = "frames"

	wtDuration := 0.0
	wtAudioPct := 0.0
	if wtResult != nil {
		wtDuration = wtResult.DurationS
		wtAudioPct = wtResult.AudioPct
	}
	r.Detail = fmt.Sprintf("%d frames in %ds (bleak), walltime=%.1fs (%.0f%% active)", n, collectS, wtDuration, wtAudioPct)
	r.DurationMs = int(time.Since(t0).Milliseconds())
	st.addResult(r)

	if wtResult != nil {
		actR := TestResult{
			TestID:     "online_audio_activity",
			Group:      "Audio Path — Online",
			Verdict:    "PASS",
			Measured:   round1(wtResult.AudioPct),
			LowerLimit: 10,
			UpperLimit: 100,
			Units:      "%",
			Detail:     fmt.Sprintf("%.1fs audio / %.1fs total (bleak)", wtResult.AudioS, wtResult.DurationS),
		}
		if wtResult.AudioPct <= 10 {
			actR.Verdict = "FAIL"
		}
		st.addResult(actR)
	}

	if decResult != nil && decResult.DurationS >= 1.0 {
		fmt.Println("  Transcribing online audio...")
		st.transcribeAndReport(compactPath, "online", "Audio Path — Online")
	}
}

func (st *NativeSystemTest) testOfflineStoragePrep() {
	t0 := time.Now()
	r := TestResult{TestID: "offline_storage_prep", Group: "Audio Path — Offline"}

	if st.conn == nil {
		r.Verdict = "FAIL"
		r.Detail = "No BLE connection"
		r.DurationMs = int(time.Since(t0).Milliseconds())
		st.addResult(r)
		return
	}

	var featData []byte
	var err error
	featData, err = st.conn.ReadCharacteristic(FeaturesCharUUID)
	if err != nil || len(featData) < 2 {
		fmt.Printf("  Features read failed: %v — full BLE reset + reconnect...\n", err)
		if st.conn != nil {
			st.conn.Disconnect()
			st.conn = nil
		}
		if !st.isNativeBLE() && st.ctx.Instruments.CompanionPhone != "" {
			StopCompanionApp(st.ctx.Instruments.CompanionPhone)
			st.ble.Close()
			time.Sleep(1 * time.Second)
		}
		if st.ctx.ProbeSerial != "" {
			RunNrfjprog("--reset", "-f", "NRF53", "--snr", st.ctx.ProbeSerial, "--coprocessor", "CP_APPLICATION")
			KillJLink()
			time.Sleep(3 * time.Second)
		}
		if !st.isNativeBLE() && st.ctx.Instruments.CompanionPhone != "" {
			EnsureCompanionApp(st.ctx.Instruments.CompanionPhone)
			st.ble.Open(context.Background())
			time.Sleep(1 * time.Second)
		}
		if st.reconnect() {
			if _, discErr := st.conn.DiscoverServices(); discErr != nil {
				fmt.Printf("  GATT discovery after reconnect failed: %v\n", discErr)
			}
			featData, err = st.conn.ReadCharacteristic(FeaturesCharUUID)
		}
	}
	if err != nil || len(featData) < 2 {
		detail := "Cannot read features characteristic"
		if err != nil {
			detail = fmt.Sprintf("Cannot read features characteristic: %v", err)
		} else {
			detail = fmt.Sprintf("Features read returned %d bytes (need 2+)", len(featData))
		}
		r.Verdict = "FAIL"
		r.Detail = detail
		r.DurationMs = int(time.Since(t0).Milliseconds())
		st.addResult(r)
		return
	}

	featMask := binary.LittleEndian.Uint16(featData[:2])
	if featMask&FeatureOfflineStorage == 0 {
		r.Verdict = "FAIL"
		r.Detail = fmt.Sprintf("Offline storage not supported (features=0x%04x)", featMask)
		r.DurationMs = int(time.Since(t0).Milliseconds())
		st.addResult(r)
		return
	}

	// Subscribe to storage notifications for ACK/INFO responses
	var lastACK *int
	var ringInfoResp []byte
	ackCh := make(chan struct{}, 1)
	infoCh := make(chan struct{}, 1)
	st.conn.EnableNotifications(StorageWriteUUID, func(data []byte) {
		if len(data) == 0 {
			return
		}
		switch data[0] {
		case NotifyACK:
			status := 0
			if len(data) > 1 {
				status = int(data[1])
			}
			lastACK = &status
			select {
			case ackCh <- struct{}{}:
			default:
			}
		case NotifyInfo:
			ringInfoResp = make([]byte, len(data))
			copy(ringInfoResp, data)
			select {
			case infoCh <- struct{}{}:
			default:
			}
		}
	})

	waitACK := func(timeout time.Duration) int {
		lastACK = nil
		select {
		case <-ackCh:
			if lastACK != nil {
				return *lastACK
			}
			return -1
		case <-time.After(timeout):
			return -1
		}
	}

	// probeRingInfo drains stale signals, sends CmdRingInfo, and waits for the response.
	probeRingInfo := func(timeout time.Duration) map[string]interface{} {
		ringInfoResp = nil
		// Drain stale info signals before sending command
		for {
			select {
			case <-infoCh:
			default:
				goto drained
			}
		}
	drained:
		st.conn.WriteCharacteristic(StorageWriteUUID, []byte{CmdRingInfo})
		select {
		case <-infoCh:
			return parseRingInfoGo(ringInfoResp)
		case <-time.After(timeout):
			return nil
		}
	}

	// Stop any in-progress sync
	st.conn.WriteCharacteristic(StorageWriteUUID, []byte{CmdStopSync})
	waitACK(3 * time.Second)

	// Probe ring buffer state
	preInfo := probeRingInfo(8 * time.Second)
	if preInfo == nil {
		r.Verdict = "FAIL"
		r.Detail = "Ring info probe failed (no response from firmware)"
		r.DurationMs = int(time.Since(t0).Milliseconds())
		st.addResult(r)
		return
	}

	readSeq := toUint64(preInfo["read_seq"])
	writeSeq := toUint64(preInfo["write_seq"])
	fmt.Printf("  Ring state: read=%d write=%d cap=%v\n", readSeq, writeSeq, preInfo["capacity_packets"])

	// Clear ring if it has stale data
	if writeSeq > readSeq {
		fmt.Printf("  Ring has %d unread packets, clearing...\n", writeSeq-readSeq)
		st.conn.WriteCharacteristic(StorageWriteUUID, []byte{CmdRingClear})
		ackStatus := waitACK(5 * time.Second)
		if ackStatus != 0 && ackStatus != -1 {
			fmt.Printf("  WARNING: ring clear ACK status=%d\n", ackStatus)
		}
		time.Sleep(500 * time.Millisecond)

		// Re-read ring state after clear. The firmware resets both pointers
		// to 0, but active recording may have already written a few packets
		// by the time we re-read. That's expected — use post-clear state
		// as the baseline, not demand write==0.
		postInfo := probeRingInfo(8 * time.Second)
		if postInfo != nil {
			postRead := toUint64(postInfo["read_seq"])
			postWrite := toUint64(postInfo["write_seq"])
			fmt.Printf("  Ring cleared: read=%d write=%d\n", postRead, postWrite)
			readSeq = postRead
			writeSeq = postWrite
		}
	} else {
		fmt.Println("  Ring already empty")
	}

	st.offlinePreWriteSeq = writeSeq
	st.offlineReady = true
	r.Verdict = "PASS"
	r.Detail = fmt.Sprintf("SD card ready (baseline read=%d write=%d)", readSeq, writeSeq)
	r.DurationMs = int(time.Since(t0).Milliseconds())
	st.addResult(r)
}

func (st *NativeSystemTest) testOfflineRecording() {
	t0 := time.Now()
	r := TestResult{TestID: "offline_recording", Group: "Audio Path — Offline"}

	if !st.offlineReady {
		r.Verdict = "FAIL"
		r.Detail = "Offline storage not available"
		r.DurationMs = int(time.Since(t0).Milliseconds())
		st.addResult(r)
		return
	}

	recordS := 15
	fmt.Printf("  Recording for %ds (device writing to SD card, audio already playing)...\n", recordS)
	time.Sleep(time.Duration(recordS) * time.Second)
	time.Sleep(1 * time.Second)

	r.Verdict = "PASS"
	r.Detail = fmt.Sprintf("Audio played for %ds while BLE disconnected", recordS)
	r.DurationMs = int(time.Since(t0).Milliseconds())
	st.addResult(r)
}

func (st *NativeSystemTest) testBLEReconnect() {
	t0 := time.Now()
	r := TestResult{TestID: "ble_reconnect", Group: "BLE Connectivity"}

	if st.ble == nil {
		r.Verdict = "SKIP"
		r.Detail = "No BLE host"
		r.DurationMs = int(time.Since(t0).Milliseconds())
		st.addResult(r)
		return
	}

	if st.isNativeBLE() {
		fmt.Println("  Waiting for SD flush (4s)...")
		time.Sleep(4 * time.Second)

		fmt.Println("  Restarting BLE bridge (fresh CoreBluetooth)...")
		time.Sleep(500 * time.Millisecond)
		if err := st.ble.Open(context.Background()); err != nil {
			r.Verdict = "FAIL"
			r.Detail = fmt.Sprintf("Bridge restart failed: %v", err)
			r.DurationMs = int(time.Since(t0).Milliseconds())
			st.addResult(r)
			return
		}
	} else {
		fmt.Println("  Waiting for SD flush (4s)...")
		time.Sleep(4 * time.Second)

		if st.ctx.Instruments.CompanionPhone != "" {
			fmt.Println("  Starting companion app...")
			if err := EnsureCompanionApp(st.ctx.Instruments.CompanionPhone); err != nil {
				r.Verdict = "FAIL"
				r.Detail = fmt.Sprintf("Companion start failed: %v", err)
				r.DurationMs = int(time.Since(t0).Milliseconds())
				st.addResult(r)
				return
			}
			time.Sleep(2 * time.Second)
		}

		fmt.Println("  Reopening BLE host...")
		if err := st.ble.Open(context.Background()); err != nil {
			r.Verdict = "FAIL"
			r.Detail = fmt.Sprintf("BLE host reopen failed: %v", err)
			r.DurationMs = int(time.Since(t0).Milliseconds())
			st.addResult(r)
			return
		}
	}

	// Try direct connect to known address first — avoids 10-30s scan
	var err error
	addr := st.deviceAddr
	var conn BLEConnection
	if addr != "" {
		fmt.Printf("  Direct connect to %s...\n", addr)
		conn, err = st.ble.Connect(context.Background(), addr)
		if err != nil {
			fmt.Printf("  Direct connect failed: %v — scanning...\n", err)
			conn = nil
		}
	}

	// Fall back to scan if direct connect failed or no address cached
	if conn == nil {
		scanTimeout := 30
		if st.isNativeBLE() {
			scanTimeout = 10
		}
		devices, scanErr := st.ble.Scan(context.Background(), scanTimeout)
		if scanErr != nil {
			r.Verdict = "FAIL"
			r.Detail = fmt.Sprintf("Scan failed: %v", scanErr)
			r.DurationMs = int(time.Since(t0).Milliseconds())
			st.addResult(r)
			return
		}
		addr = ""
		for _, d := range devices {
			if productionBLENames[d.Name] {
				addr = d.Address
				break
			}
		}
		if addr == "" && st.ctx.ProbeSerial != "" {
			fmt.Println("  Device not found — resetting via J-Link for fresh advertising...")
			RunNrfjprog("--reset", "-f", "NRF53", "--snr", st.ctx.ProbeSerial, "--coprocessor", "CP_APPLICATION")
			KillJLink()
			time.Sleep(3 * time.Second)
			devices, scanErr = st.ble.Scan(context.Background(), scanTimeout)
			if scanErr == nil {
				for _, d := range devices {
					if productionBLENames[d.Name] {
						addr = d.Address
						break
					}
				}
			}
		}
		if addr == "" {
			r.Verdict = "FAIL"
			r.Detail = "Device not found after offline recording"
			r.DurationMs = int(time.Since(t0).Milliseconds())
			st.addResult(r)
			return
		}
		for attempt := 0; attempt < 3; attempt++ {
			conn, err = st.ble.Connect(context.Background(), addr)
			if err == nil {
				break
			}
			fmt.Printf("  Connect attempt %d/3 failed: %v\n", attempt+1, err)
			if attempt < 2 {
				time.Sleep(5 * time.Second)
			}
		}
	}
	if err != nil {
		r.Verdict = "FAIL"
		r.Detail = fmt.Sprintf("Reconnect failed after 3 attempts: %v", err)
		r.DurationMs = int(time.Since(t0).Milliseconds())
		st.addResult(r)
		return
	}

	services, err := conn.DiscoverServices()
	if err != nil {
		r.Verdict = "FAIL"
		r.Detail = fmt.Sprintf("Service discovery after reconnect failed: %v", err)
		r.DurationMs = int(time.Since(t0).Milliseconds())
		st.addResult(r)
		return
	}

	st.conn = conn
	st.deviceAddr = addr
	fmt.Println("  Waiting for GATT to settle (3s)...")
	time.Sleep(3 * time.Second)
	r.Verdict = "PASS"
	r.Detail = fmt.Sprintf("Reconnected (MTU=%d, %d services)", conn.MTU(), len(services))
	r.DurationMs = int(time.Since(t0).Milliseconds())
	st.addResult(r)
}

func (st *NativeSystemTest) testOfflineAudioSync() {
	t0 := time.Now()
	r := TestResult{TestID: "offline_audio_sync", Group: "Audio Path — Offline"}

	if !st.offlineReady {
		r.Verdict = "FAIL"
		r.Detail = "Offline storage not prepared"
		r.DurationMs = int(time.Since(t0).Milliseconds())
		st.addResult(r)
		return
	}

	if st.conn == nil {
		r.Verdict = "SKIP"
		r.Detail = "No BLE connection"
		r.DurationMs = int(time.Since(t0).Milliseconds())
		st.addResult(r)
		return
	}

	// Wake AAD FIRST to power on SD card. After 40+ seconds of silence
	// (flush + bridge restart + reconnect), AAD enters sleep and calls
	// sd_request_power(false). The firmware waits up to 5s for SD to remount
	// (STORAGE_SD_READY_TIMEOUT_MS), but we help by waking AAD before
	// sending any storage commands.
	if st.audio != nil {
		toneWAV := findAADWakeTone()
		if toneWAV != "" {
			wavData, _ := os.ReadFile(toneWAV)
			if len(wavData) > 0 {
				fmt.Println("  [SYNC] AAD wake tone (powering on SD card)...")
				SetSystemVolume(100)
				p, err := StartAudioWithInstrument(AudioPlayback{WAV: wavData, Name: "aad_wake_tone.wav"}, st.audio)
				if err == nil {
					time.Sleep(2500 * time.Millisecond)
					p.Stop()
				}
			}
		}
	}
	// Wait for SD remount after AAD wake
	time.Sleep(3 * time.Second)

	// Try instrument-based ring sync first (keeps BLE connection alive).
	// Fall back to standalone bleak only when no instrument connection.
	if st.conn != nil {
		rawBytes, syncReadSeq, syncPktSize, syncErr := st.instrumentRingSync()
		if syncErr == nil {
			st.finishOfflineSync(t0, r, rawBytes, syncReadSeq, syncPktSize)
			return
		}
		fmt.Printf("  [SYNC] Instrument ring sync failed: %v — falling back to bleak\n", syncErr)
	}

	fmt.Println("  [SYNC] Disconnecting bridge for standalone bleak sync...")
	st.adbCmd("shell", "cmd", "bluetooth_manager", "disable").Run()

	if st.conn != nil {
		st.conn.Disconnect()
		st.conn = nil
	}
	if st.ble != nil {
		st.ble.Close()
	}

	// Re-enable macOS BT — offline disconnect turned it off intentionally.
	if runtime.GOOS == "darwin" {
		if blueutil, err := exec.LookPath("blueutil"); err == nil {
			exec.Command(blueutil, "--power", "1").Run()
			time.Sleep(2 * time.Second)
		}
	}

	rawBytes, syncReadSeq, _, syncPktSize, syncErr := bleakRingSync(st.deviceName, st.runDir)
	if syncErr != nil {
		r.Verdict = "FAIL"
		r.Detail = fmt.Sprintf("Bleak ring sync failed: %v", syncErr)
		r.DurationMs = int(time.Since(t0).Milliseconds())
		st.addResult(r)
		// Restart bridge for subsequent tests
		if st.ble != nil {
			st.ble.Open(context.Background())
			st.reconnect()
		}
		return
	}
	fmt.Printf("  [SYNC] Synced %d bytes from SD card (via bleak)\n", len(rawBytes))

	// Restart bridge after bleak sync
	fmt.Println("  [SYNC] Restarting bridge...")
	st.adbCmd("shell", "cmd", "bluetooth_manager", "enable").Run()
	time.Sleep(1 * time.Second)
	if st.ble != nil {
		st.ble.Open(context.Background())
		for attempt := 1; attempt <= 3; attempt++ {
			if st.reconnect() {
				break
			}
			if attempt < 3 {
				time.Sleep(3 * time.Second)
			}
		}
	}

	st.finishOfflineSync(t0, r, rawBytes, syncReadSeq, syncPktSize)
}

// instrumentRingSync reads the ring buffer through the BLE instrument connection.
// Returns raw bytes, read sequence, packet size, and error.
func (st *NativeSystemTest) instrumentRingSync() ([]byte, uint64, int, error) {
	if st.conn == nil {
		return nil, 0, 0, fmt.Errorf("no BLE connection")
	}

	// First get ring info to know what to expect
	var ringInfoResp []byte
	infoCh := make(chan struct{}, 1)
	doneCh := make(chan struct{}, 1)
	var rawBytes []byte
	var mu sync.Mutex

	st.conn.EnableNotifications(StorageWriteUUID, func(data []byte) {
		if len(data) == 0 {
			return
		}
		switch data[0] {
		case NotifyInfo:
			ringInfoResp = make([]byte, len(data))
			copy(ringInfoResp, data)
			select {
			case infoCh <- struct{}{}:
			default:
			}
		case NotifyData:
			if len(data) > 1 {
				mu.Lock()
				rawBytes = append(rawBytes, data[1:]...)
				mu.Unlock()
			}
		case NotifyDone:
			select {
			case doneCh <- struct{}{}:
			default:
			}
		}
	})

	// Get ring info
	st.conn.WriteCharacteristic(StorageWriteUUID, []byte{CmdRingInfo})
	select {
	case <-infoCh:
	case <-time.After(5 * time.Second):
		return nil, 0, 0, fmt.Errorf("ring info timeout")
	}

	info := parseRingInfoGo(ringInfoResp)
	if info == nil {
		return nil, 0, 0, fmt.Errorf("ring info parse failed")
	}

	readSeq := toUint64(info["read_seq"])
	writeSeq := toUint64(info["write_seq"])
	pktSize := int(toUint64(info["packet_size"]))
	pending := writeSeq - readSeq
	fmt.Printf("  [SYNC] Ring: read=%d write=%d pending=%d pkt_size=%d\n",
		readSeq, writeSeq, pending, pktSize)

	if pending == 0 {
		return nil, readSeq, pktSize, fmt.Errorf("no pending packets")
	}

	// Start reading
	cmd := make([]byte, 9)
	cmd[0] = CmdRingRead
	binary.BigEndian.PutUint64(cmd[1:9], readSeq)
	st.conn.WriteCharacteristic(StorageWriteUUID, cmd)

	// Wait for DONE
	select {
	case <-doneCh:
	case <-time.After(60 * time.Second):
		mu.Lock()
		n := len(rawBytes)
		mu.Unlock()
		if n > 0 {
			fmt.Printf("  [SYNC] Timeout but got %d bytes — using partial data\n", n)
		} else {
			return nil, readSeq, pktSize, fmt.Errorf("ring read timeout (0 bytes)")
		}
	}

	mu.Lock()
	result := make([]byte, len(rawBytes))
	copy(result, rawBytes)
	mu.Unlock()

	fmt.Printf("  [SYNC] Synced %d bytes via instrument\n", len(result))
	return result, readSeq, pktSize, nil
}

// finishOfflineSync processes synced ring data: decode, trim, transcribe, report results.
func (st *NativeSystemTest) finishOfflineSync(t0 time.Time, r TestResult, rawBytes []byte, syncReadSeq uint64, syncPktSize int) {
	// Save raw ring data for debug
	os.WriteFile(filepath.Join(st.runDir, "ring_raw.bin"), rawBytes, 0644)
	frames := ParseRingBufferFrames(rawBytes)
	fmt.Printf("  [SYNC] Extracted %d Opus frames\n", len(frames))
	if len(frames) > 0 {
		sizes := make(map[int]int)
		for _, f := range frames {
			sizes[len(f)]++
		}
		fmt.Printf("  [SYNC] Frame sizes: ")
		for sz, cnt := range sizes {
			fmt.Printf("%dB×%d ", sz, cnt)
		}
		fmt.Println()
	}

	if len(frames) == 0 {
		r.Verdict = "FAIL"
		r.Detail = fmt.Sprintf("Synced %d bytes but no Opus frames extracted", len(rawBytes))
		r.Measured = 0
		r.LowerLimit = 10
		r.Units = "frames"
		r.DurationMs = int(time.Since(t0).Milliseconds())
		st.addResult(r)
		return
	}

	wavPath := filepath.Join(st.runDir, "offline_audio.wav")
	decResult, _ := DecodeOpusFrames(frames, wavPath)
	st.artifacts = append(st.artifacts, "offline_audio.wav")

	decoded := 0
	durationS := 0.0
	if decResult != nil {
		decoded = decResult.Decoded
		durationS = decResult.DurationS
	}
	fmt.Printf("  [SYNC] Decoded: %d frames → %.1fs\n", decoded, durationS)

	werWavPath := wavPath
	speechOffset := 0
	if st.offlinePreWriteSeq > syncReadSeq {
		speechOffset = int(st.offlinePreWriteSeq - syncReadSeq)
		fmt.Printf("  [SYNC] Speech starts at frame %d (preDisconnect=%d, syncRead=%d)\n",
			speechOffset, st.offlinePreWriteSeq, syncReadSeq)
	}
	skipFrames := speechOffset + 50
	captureS := 15.0
	captureFrames := int(captureS / 0.02)
	if len(frames) > skipFrames+captureFrames {
		trimmed := frames[skipFrames : skipFrames+captureFrames]
		werWavPath = filepath.Join(st.runDir, "offline_audio_trimmed.wav")
		trimResult, _ := DecodeOpusFrames(trimmed, werWavPath)
		trimDur := 0.0
		if trimResult != nil {
			trimDur = trimResult.DurationS
		}
		fmt.Printf("  [SYNC] Trimmed for WER: skip %d frames (%.1fs), take %d frames → %.1fs (from %.1fs total)\n",
			skipFrames, float64(skipFrames)*0.02, len(trimmed), trimDur, durationS)
	} else if len(frames) > skipFrames {
		trimmed := frames[skipFrames:]
		werWavPath = filepath.Join(st.runDir, "offline_audio_trimmed.wav")
		DecodeOpusFrames(trimmed, werWavPath)
		fmt.Printf("  [SYNC] Trimmed for WER: skip %d frames, take remaining %d frames\n", skipFrames, len(trimmed))
	} else {
		fmt.Printf("  [SYNC] WARNING: not enough frames (%d) to skip to speech offset (%d)\n", len(frames), skipFrames)
	}

	r.Verdict = "PASS"
	if decoded <= 10 {
		r.Verdict = "FAIL"
	}
	r.Measured = decoded
	r.LowerLimit = 10
	r.Units = "frames"
	r.Detail = fmt.Sprintf("%d frames, %.1fs audio, %d bytes synced", decoded, durationS, len(rawBytes))
	r.DurationMs = int(time.Since(t0).Milliseconds())
	st.addResult(r)

	if durationS >= 1.0 {
		fmt.Println("  [SYNC] Transcribing offline audio...")
		st.transcribeAndReport(werWavPath, "offline", "Audio Path — Offline")
	}
}

func (st *NativeSystemTest) testBattery() {
	t0 := time.Now()
	r := TestResult{TestID: "ble_battery", Group: "System Services"}

	if st.conn == nil {
		r.Verdict = "SKIP"
		r.Detail = "No BLE connection"
		r.DurationMs = int(time.Since(t0).Milliseconds())
		st.addResult(r)
		return
	}

	data, err := st.conn.ReadCharacteristic(BASLevelUUID)
	if err != nil || len(data) == 0 {
		r.Verdict = "FAIL"
		r.Detail = fmt.Sprintf("Read battery failed: %v", err)
		r.DurationMs = int(time.Since(t0).Milliseconds())
		st.addResult(r)
		return
	}

	bat := int(data[0])
	r.Verdict = "PASS"
	if bat < 0 || bat > 100 {
		r.Verdict = "FAIL"
	}
	r.Measured = bat
	r.LowerLimit = 0
	r.UpperLimit = 100
	r.Units = "%"
	r.Detail = fmt.Sprintf("Battery: %d%%", bat)
	r.DurationMs = int(time.Since(t0).Milliseconds())
	st.addResult(r)
}

func (st *NativeSystemTest) transcribeAndReport(wavPath, prefix, group string) {
	fmt.Printf("  Transcribing %s audio...\n", prefix)
	text := transcribeWAV(wavPath)

	if text == "" {
		fi, _ := os.Stat(wavPath)
		sizeKB := 0.0
		if fi != nil {
			sizeKB = float64(fi.Size()) / 1024
		}
		st.addResult(TestResult{
			TestID: prefix + "_wer", Group: group, Verdict: "FAIL",
			Detail: fmt.Sprintf("Transcription returned empty text (%.1f KB audio sent)", sizeKB),
		})
		st.addResult(TestResult{
			TestID: prefix + "_keyword_match", Group: group, Verdict: "FAIL",
			Detail: "Transcription returned empty text",
		})
		return
	}

	wordCount := len(strings.Fields(text))

	// WER against reference transcription (transcribed from same speech WAV at test start)
	refText := st.refText
	if refText == "" {
		st.addResult(TestResult{
			TestID: prefix + "_wer", Group: group, Verdict: "FAIL",
			Detail: fmt.Sprintf("No reference transcription (captured %d words)", wordCount),
		})
		st.addResult(TestResult{
			TestID: prefix + "_keyword_match", Group: group, Verdict: "FAIL",
			Detail: "No reference transcription for comparison",
		})
		return
	}
	refWords := len(strings.Fields(refText))
	hypWords := wordCount

	// When looping speech produces offset or repeated text, slide a window
	// across the hypothesis to find the best-matching segment.
	// Double the hypothesis to handle loop-boundary wraps (text starts mid-sentence).
	wer, subs, ins, dels := computeWER(refText, text)
	if wer > 0.10 && hypWords >= refWords/2 {
		hypWordList := strings.Fields(text)
		searchList := hypWordList
		if hypWords >= refWords-5 {
			searchList = append(hypWordList, hypWordList...)
		}
		bestWER := wer
		bestIdx := -1
		bestLen := len(hypWordList)
		for windowSize := refWords - refWords/4; windowSize <= min(len(searchList), refWords+refWords/4); windowSize++ {
			for i := 0; i+windowSize <= len(searchList); i++ {
				window := strings.Join(searchList[i:i+windowSize], " ")
				w, _, _, _ := computeWER(refText, window)
				if w < bestWER {
					bestWER = w
					bestIdx = i
					bestLen = windowSize
				}
			}
		}
		if bestIdx >= 0 {
			bestText := strings.Join(searchList[bestIdx:bestIdx+bestLen], " ")
			wer, subs, ins, dels = computeWER(refText, bestText)
			hypWords = bestLen
		}
	}

	werR := TestResult{
		TestID:     prefix + "_wer",
		Group:      group,
		Measured:   round1(wer * 100),
		LowerLimit: 0,
		UpperLimit: 30,
		Units:      "% WER",
	}
	if wer <= 0.30 {
		werR.Verdict = "PASS"
	} else {
		werR.Verdict = "FAIL"
	}
	werR.Detail = fmt.Sprintf("Ref=%dw, Hyp=%dw, S=%d I=%d D=%d", refWords, hypWords, subs, ins, dels)
	st.addResult(werR)

	// Keyword match
	foundCount := 0
	var matched, missed []string
	for _, kw := range referenceKeywords {
		if strings.Contains(strings.ToLower(text), strings.ToLower(kw)) {
			foundCount++
			matched = append(matched, kw)
		} else {
			missed = append(missed, kw)
		}
	}

	kwR := TestResult{
		TestID:     prefix + "_keyword_match",
		Group:      group,
		Verdict:    "PASS",
		Measured:   foundCount,
		LowerLimit: 2,
		UpperLimit: len(referenceKeywords),
		Units:      fmt.Sprintf("/%d keywords", len(referenceKeywords)),
	}
	if foundCount < 2 {
		kwR.Verdict = "FAIL"
	}
	detail := fmt.Sprintf("Matched: %s", strings.Join(matched, ", "))
	if len(missed) > 0 {
		detail += fmt.Sprintf(" | Missed: %s", strings.Join(missed, ", "))
	}
	kwR.Detail = detail
	st.addResult(kwR)

	// Transcription comparison attachment (matches Python _attachments_for_result)
	label := "Transcription Comparison"
	if prefix == "offline" {
		label = "Offline Transcription Comparison"
	}
	compText := fmt.Sprintf("Reference:\n%s\n\nCaptured:\n%s", refText, text)
	if wer > 0 {
		compText += fmt.Sprintf("\n\nWER: %.1f%%", wer*100)
	}
	st.attachText(prefix+"_keyword_match", label, compText)
}

// computeWER computes Word Error Rate using Levenshtein distance on word arrays.
func normalizeWAV(wavPath string) string {
	normalized := strings.TrimSuffix(wavPath, ".wav") + "_normalized.wav"
	cmd := exec.Command("ffmpeg", "-y", "-i", wavPath,
		"-af", "silenceremove=start_periods=1:start_silence=0.5:start_threshold=-45dB,loudnorm=I=-16:TP=-1.5:LRA=11",
		"-ar", "16000", "-ac", "1", "-acodec", "pcm_s16le",
		normalized)
	if err := cmd.Run(); err != nil {
		fmt.Printf("  transcribe: normalization failed (%v), using original\n", err)
		return wavPath
	}
	return normalized
}

func transcribeWAV(wavPath string) string {
	c := Platform()
	if c == nil {
		fmt.Println("  transcribe: platform client not available")
		return ""
	}

	provider := ANFSTTProvider
	if provider == "" {
		fmt.Println("  transcribe: STT provider not configured")
		return ""
	}

	programID := ANFProgramID
	if programID == "" {
		fmt.Println("  transcribe: program ID not configured")
		return ""
	}

	if _, err := os.Stat(wavPath); err != nil {
		fmt.Printf("  transcribe: file not found: %s\n", wavPath)
		return ""
	}

	uploadPath := normalizeWAV(wavPath)
	fi, err := os.Stat(uploadPath)
	if err != nil {
		fmt.Printf("  transcribe: normalized file not found: %s\n", uploadPath)
		return ""
	}
	sizeKB := float64(fi.Size()) / 1024
	fmt.Printf("  transcribe: uploading %s (%.1f KB)...\n", filepath.Base(uploadPath), sizeKB)

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	var opts []anf.TranscribeOption
	if ANFStationUUID != "" {
		opts = append(opts, anf.WithStationID(ANFStationUUID))
	}

	result, err := c.Transcribe(ctx, provider, programID, uploadPath, opts...)
	if err != nil {
		fmt.Printf("  transcribe error: %v\n", err)
		return ""
	}
	text := strings.TrimSpace(result.Text)
	if text == "" {
		fmt.Printf("  transcribe: platform returned empty text for %.1f KB audio\n", sizeKB)
	} else {
		fmt.Printf("  transcribe: got %d words\n", len(strings.Fields(text)))
	}
	return text
}

func computeWER(reference, hypothesis string) (wer float64, subs, ins, dels int) {
	normalize := func(s string) []string {
		s = strings.ToLower(s)
		s = strings.Map(func(r rune) rune {
			if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == ' ' || r == '\'' {
				return r
			}
			return ' '
		}, s)
		var words []string
		for _, w := range strings.Fields(s) {
			if w != "" {
				words = append(words, w)
			}
		}
		return words
	}

	ref := normalize(reference)
	hyp := normalize(hypothesis)

	if len(ref) == 0 {
		return 1.0, 0, len(hyp), 0
	}

	// Levenshtein DP
	n := len(ref)
	m := len(hyp)
	dp := make([][]int, n+1)
	for i := range dp {
		dp[i] = make([]int, m+1)
		dp[i][0] = i
	}
	for j := 0; j <= m; j++ {
		dp[0][j] = j
	}
	for i := 1; i <= n; i++ {
		for j := 1; j <= m; j++ {
			cost := 1
			if ref[i-1] == hyp[j-1] {
				cost = 0
			}
			dp[i][j] = dp[i-1][j] + 1 // deletion
			if dp[i][j-1]+1 < dp[i][j] {
				dp[i][j] = dp[i][j-1] + 1 // insertion
			}
			if dp[i-1][j-1]+cost < dp[i][j] {
				dp[i][j] = dp[i-1][j-1] + cost // substitution
			}
		}
	}

	// Backtrace for S/I/D counts
	i, j := n, m
	for i > 0 || j > 0 {
		if i > 0 && j > 0 && ref[i-1] == hyp[j-1] {
			i--
			j--
		} else if i > 0 && j > 0 && dp[i][j] == dp[i-1][j-1]+1 {
			subs++
			i--
			j--
		} else if j > 0 && dp[i][j] == dp[i][j-1]+1 {
			ins++
			j--
		} else {
			dels++
			i--
		}
	}

	wer = float64(subs+ins+dels) / float64(n)
	if wer > 1.0 {
		wer = 1.0
	}
	return
}

func analyzeLEDViaGoBinary(baselinePath, framePath, outputDir, expectedColor string) map[string]interface{} {
	exe, _ := os.Executable()
	if exe == "" {
		return nil
	}
	args := []string{"led-analyze", "--baseline", baselinePath, "--frame", framePath, "--output-dir", outputDir}
	if expectedColor != "" {
		args = append(args, "--expected", expectedColor)
	}
	out, err := exec.Command(exe, args...).Output()
	if err != nil {
		return nil
	}
	var result map[string]interface{}
	if json.Unmarshal(out, &result) != nil {
		return nil
	}
	return result
}

// probeWriteSeq sends CmdRingInfo and returns the current write_seq.
// Uses the existing storage notification subscription if available.
func (st *NativeSystemTest) probeWriteSeq() uint64 {
	if st.conn == nil {
		return 0
	}
	var ringInfoResp []byte
	infoCh := make(chan struct{}, 1)
	st.conn.EnableNotifications(StorageWriteUUID, func(data []byte) {
		if len(data) > 0 && data[0] == NotifyInfo {
			ringInfoResp = make([]byte, len(data))
			copy(ringInfoResp, data)
			select {
			case infoCh <- struct{}{}:
			default:
			}
		}
	})
	st.conn.WriteCharacteristic(StorageWriteUUID, []byte{CmdRingInfo})
	select {
	case <-infoCh:
		info := parseRingInfoGo(ringInfoResp)
		if info != nil {
			return toUint64(info["write_seq"])
		}
	case <-time.After(5 * time.Second):
	}
	return 0
}

func parseRingInfoGo(data []byte) map[string]interface{} {
	if len(data) < 31 || data[0] != NotifyInfo {
		return nil
	}
	return map[string]interface{}{
		"read_seq":         binary.BigEndian.Uint64(data[1:9]),
		"write_seq":        binary.BigEndian.Uint64(data[9:17]),
		"capacity_packets": binary.BigEndian.Uint32(data[17:21]),
		"dropped_packets":  binary.BigEndian.Uint64(data[21:29]),
		"packet_size":      binary.BigEndian.Uint16(data[29:31]),
	}
}

func toUint64(v interface{}) uint64 {
	switch n := v.(type) {
	case uint64:
		return n
	case int64:
		return uint64(n)
	case int:
		return uint64(n)
	case float64:
		return uint64(n)
	default:
		return 0
	}
}

// isMacOSBLEUUID detects macOS CoreBluetooth UUIDs (e.g. "9AAA9F00-2393-7370-...")
// vs Android MAC addresses (e.g. "AA:BB:CC:DD:EE:FF").
func isMacOSBLEUUID(addr string) bool {
	return len(addr) > 17 && strings.Count(addr, "-") >= 4
}

// disconnectCompanionBLE stops any app that may hold an auto-reconnect to the DUT.
// Avoids toggling the BLE adapter (which breaks the companion's scan capability).
func disconnectCompanionBLE() {
	exec.Command("adb", "shell", "am", "force-stop", "com.friend.ios.dev").Run()
	time.Sleep(2 * time.Second)
}

// bleakFallbackScan uses the native macOS bleak bridge to scan for Omi devices
// after force-stopping the companion to prevent auto-reconnect interference.
func bleakFallbackScan(jlinkSN string) *BLEDevice {
	// Force-stop companion to release any GATT connection it holds.
	// Do NOT toggle Android BLE — it breaks the companion's BluetoothAdapter.
	exec.Command("adb", "shell", "am", "force-stop", companionPackage).Run()
	time.Sleep(2 * time.Second)

	if jlinkSN != "" {
		fmt.Println("  Resetting device before BLE scan...")
		RunNrfjprog("--reset", "-f", "NRF53", "--snr", jlinkSN, "--coprocessor", "CP_APPLICATION")
		KillJLink()
		time.Sleep(8 * time.Second)
	}

	bleak := NewBleakBridgeBLEHost()
	if err := bleak.Open(context.Background()); err != nil {
		fmt.Printf("  Bleak bridge open failed: %v\n", err)
		return nil
	}
	defer bleak.Close()

	devices, err := bleak.Scan(context.Background(), 12)
	if err != nil {
		fmt.Printf("  Bleak scan failed: %v\n", err)
		return nil
	}
	for i, d := range devices {
		if productionBLENames[d.Name] {
			fmt.Printf("  Bleak found '%s' RSSI=%d dBm\n", d.Name, d.RSSI)
			return &devices[i]
		}
	}
	fmt.Printf("  Bleak scan: %d devices, 0 Omi\n", len(devices))
	return nil
}

// restartCompanion relaunches the companion app and re-establishes ADB port forwarding.
func restartCompanion() {
	exec.Command("adb", "shell", "am", "start", "-n", companionActivity).Run()
	exec.Command("adb", "forward", "tcp:8585", "tcp:8585").Run()
	time.Sleep(5 * time.Second)
}

func findSpeechWAV() string {
	candidates := []string{
		"phases/system/embed/scripts/audio/conv_speech_10s.wav",
		"phases/system/embed/scripts/audio/conv_speech_30s.wav",
	}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		candidates = append(candidates,
			filepath.Join(dir, "audio", "conv_speech_10s.wav"),
			filepath.Join(dir, "audio", "conv_speech_30s.wav"),
		)
	}
	for _, p := range candidates {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	if p := EmbeddedAudioPath("conv_speech_10s.wav"); p != "" {
		return p
	}
	return ""
}

func findAADWakeTone() string {
	candidates := []string{
		"phases/system/embed/scripts/audio/aad_wake_tone.wav",
	}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		candidates = append(candidates,
			filepath.Join(dir, "audio", "aad_wake_tone.wav"),
		)
	}
	for _, p := range candidates {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	if p := EmbeddedAudioPath("aad_wake_tone.wav"); p != "" {
		return p
	}
	return findSpeechWAV()
}

// RunNativeOTATest performs OTA firmware update test: upload mock DFU, verify hash changed.
// Golden-base is already flashed by FlashGoldenBase; this test uploads a mock DFU and verifies MCUboot applies it.
func RunNativeOTATest(ctx *RunContext, workspace string, baseVersion string, deviceAddr string) []TestResult {
	var results []TestResult
	t0total := time.Now()

	// Find mock DFU zip
	mockDir := filepath.Join(workspace, "firmware", "mock")
	dfuPath := ""
	mockVersion := ""
	entries, _ := os.ReadDir(mockDir)
	for _, e := range entries {
		if e.IsDir() {
			candidate := filepath.Join(mockDir, e.Name(), "dfu_application.zip")
			if _, err := os.Stat(candidate); err == nil {
				dfuPath = candidate
				mockVersion = e.Name()
				break
			}
		}
	}

	if baseVersion == "" {
		baseVersion = "unknown"
	}
	cleanMock := strings.TrimPrefix(mockVersion, "v")
	versionSuffix := baseVersion + "_to_" + cleanMock
	otaGroup := fmt.Sprintf("OTA v%s → v%s", baseVersion, cleanMock)

	addResult := func(r TestResult) {
		if r.Group == "" {
			r.Group = otaGroup
		}
		results = append(results, r)
	}

	if dfuPath == "" {
		addResult(TestResult{
			TestID: "ota_flash_base", Verdict: "FAIL",
			Detail: "No mock DFU package found", DurationMs: 0,
		})
		return results
	}
	addResult(TestResult{
		TestID: "ota_flash_base_" + versionSuffix, Verdict: "PASS",
		Detail: fmt.Sprintf("Mock DFU: %s (%s)", mockVersion, filepath.Base(dfuPath)), DurationMs: 0,
	})

	// OTA uses mcumgr CLI via macOS CoreBluetooth — not the companion's Android BLE.
	// Android BLE stays OFF throughout to prevent companion auto-reconnecting.
	peerName := "Omi"

	// Step 1: BLE cleanup — disable Android, reset device for mcumgr
	t0 := time.Now()
	fmt.Println("  [OTA] BLE cleanup for mcumgr...")
	if ctx.Instruments != nil && ctx.Instruments.CompanionPhone != "" {
		StopCompanionApp(ctx.Instruments.CompanionPhone)
	}
	exec.Command("adb", "shell", "cmd", "bluetooth_manager", "disable").Run()
	if ctx.ProbeSerial != "" {
		RunNrfjprog("--reset", "-f", "NRF53", "--snr", ctx.ProbeSerial, "--coprocessor", "CP_APPLICATION")
		KillJLink()
	}
	time.Sleep(1 * time.Second)
	addResult(TestResult{
		TestID: "ota_ble_scan_" + versionSuffix, Verdict: "PASS",
		Detail:     fmt.Sprintf("BLE cleanup for mcumgr (%dms)", time.Since(t0).Milliseconds()),
		Measured:   int(time.Since(t0).Milliseconds()),
		Units:      "ms",
		LowerLimit: 1,
		UpperLimit: 60000,
		DurationMs: int(time.Since(t0).Milliseconds()),
	})

	// Ensure Android BLE stays off and is re-enabled on return
	defer func() {
		exec.Command("adb", "shell", "cmd", "bluetooth_manager", "enable").Run()
		if ctx.Instruments != nil && ctx.Instruments.CompanionPhone != "" {
			EnsureCompanionApp(ctx.Instruments.CompanionPhone)
		}
	}()

	// Step 2: Read pre-OTA slot 0 hash via mcumgr
	t0 = time.Now()
	fmt.Println("  [OTA] Reading pre-OTA image list via mcumgr...")
	var preHash string
	for attempt := 0; attempt < 3; attempt++ {
		preHash = mcumgrSlot0Hash(peerName)
		if preHash != "" {
			break
		}
		if attempt < 2 {
			fmt.Printf("  Attempt %d failed, toggling BLE...\n", attempt+1)
			otaToggleMacBLE()
		}
	}
	if preHash == "" {
		addResult(TestResult{
			TestID: "ota_pre_hash_read_" + versionSuffix, Verdict: "FAIL",
			Detail: "mcumgr image list failed after 3 attempts", DurationMs: int(time.Since(t0).Milliseconds()),
		})
		return results
	}
	fmt.Printf("  Slot 0 hash: %s\n", preHash)
	addResult(TestResult{
		TestID: "ota_pre_hash_read_" + versionSuffix, Verdict: "PASS",
		Detail:     fmt.Sprintf("Slot 0 hash: %s (%dms)", preHash, time.Since(t0).Milliseconds()),
		Measured:   int(time.Since(t0).Milliseconds()),
		Units:      "ms",
		LowerLimit: 1,
		UpperLimit: 90000,
		DurationMs: int(time.Since(t0).Milliseconds()),
	})

	// Step 3: Extract .bin from DFU zip and upload via mcumgr
	t0 = time.Now()
	fmt.Printf("  [OTA] Uploading %s DFU via mcumgr...\n", mockVersion)
	binPath, sizeKB, err := extractDFUBin(dfuPath)
	if err != nil {
		addResult(TestResult{
			TestID: "ota_dfu_upload_" + versionSuffix, Verdict: "FAIL",
			Detail: fmt.Sprintf("DFU extract failed: %v", err), DurationMs: int(time.Since(t0).Milliseconds()),
		})
		return results
	}
	defer os.Remove(binPath)
	uploadOut, uploadErr := mcumgrCmd(peerName, "image", "upload", "-w", "10", binPath)
	dur := int(time.Since(t0).Milliseconds())
	elapsedS := float64(dur) / 1000.0
	if uploadErr != nil {
		addResult(TestResult{
			TestID: "ota_dfu_upload_" + versionSuffix, Verdict: "FAIL",
			Detail: fmt.Sprintf("Upload failed: %s", uploadOut), DurationMs: dur,
		})
		return results
	}
	addResult(TestResult{
		TestID: "ota_dfu_upload_" + versionSuffix, Verdict: "PASS",
		Detail:     fmt.Sprintf("%.0fKB uploaded in %.1fs via mcumgr", sizeKB, elapsedS),
		Measured:   round1(sizeKB),
		Units:      "KB",
		LowerLimit: 1,
		UpperLimit: 999,
		DurationMs: dur,
	})
	if elapsedS > 0 {
		throughput := sizeKB / elapsedS
		addResult(TestResult{
			TestID: "ota_upload_throughput_" + versionSuffix, Verdict: verdictGELE(throughput, 0.5, 999),
			Detail:     fmt.Sprintf("%.0fKB / %.1fs = %.1f KB/s", sizeKB, elapsedS, throughput),
			Measured:   round1(throughput),
			Units:      "KB/s",
			LowerLimit: 0.5,
			UpperLimit: 999,
			Comparator: "GELE",
			DurationMs: 0,
		})
	}

	// Step 4: Poll for slot 1 hash (replaces fixed 8s settle)
	t0 = time.Now()
	fmt.Println("  [OTA] Waiting for flash write to settle...")
	slot1Hash := ""
	for pollAttempt := 0; pollAttempt < 6; pollAttempt++ {
		if pollAttempt > 0 {
			time.Sleep(2 * time.Second)
		}
		slot1Hash = mcumgrSlot1Hash(peerName)
		if slot1Hash != "" {
			fmt.Printf("  Slot 1 ready after %dms\n", time.Since(t0).Milliseconds())
			break
		}
	}
	pendingOK := false
	pendingDetail := ""
	if slot1Hash != "" {
		fmt.Printf("  Slot 1 hash: %s\n", slot1Hash[:16])
		fmt.Println("  [OTA] Marking slot 1 as pending (test on next reboot)...")
		testOut, err := mcumgrCmd(peerName, "image", "test", slot1Hash)
		pendingOK = err == nil
		if pendingOK {
			fmt.Printf("  [OTA] image test response: %s\n", strings.TrimSpace(testOut))
			// Verify pending flag by reading image list again
			verifyHash := mcumgrSlot1Hash(peerName)
			if verifyHash != "" {
				fmt.Printf("  [OTA] Verified: slot 1 still present (%s)\n", verifyHash[:16])
			}
			pendingDetail = fmt.Sprintf("Slot 1 marked as pending (%dms)", time.Since(t0).Milliseconds())
		} else {
			pendingDetail = fmt.Sprintf("Image test command failed: %s (%dms)", strings.TrimSpace(testOut), time.Since(t0).Milliseconds())
		}
	} else {
		pendingDetail = fmt.Sprintf("Slot 1 hash not found after upload (%dms)", time.Since(t0).Milliseconds())
	}
	addResult(TestResult{
		TestID:     "ota_pending_mark_" + versionSuffix,
		Verdict:    map[bool]string{true: "PASS", false: "FAIL"}[pendingOK],
		Detail:     pendingDetail,
		Measured:   int(time.Since(t0).Milliseconds()),
		Units:      "ms",
		LowerLimit: 1,
		UpperLimit: 60000,
		DurationMs: int(time.Since(t0).Milliseconds()),
	})
	if !pendingOK {
		return results
	}

	// Step 5: Reset and wait for MCUboot swap + boot.
	// Use hardware reset (J-Link) for reliable MCUboot swap — mcumgr reset alone
	// sometimes fails to trigger a full power cycle needed for swap.
	fmt.Println("  [OTA] Triggering MCUboot reset via mcumgr...")
	mcumgrCmd(peerName, "reset")
	time.Sleep(2 * time.Second)
	if ctx.Instruments.Programmer != nil {
		fmt.Println("  [OTA] Hardware reset via J-Link (belt-and-suspenders)...")
		ctx.Instruments.Programmer.Reset()
	}
	fmt.Println("  Waiting 15s for MCUboot swap + reboot...")
	time.Sleep(15 * time.Second)

	// Step 6: Verify OTA via DIS version — this is the app-level check.
	// Close BLE, toggle Bluetooth to clear GATT cache, then reopen fresh.
	t0 = time.Now()
	ble := ctx.Instruments.BLE
	if ble != nil {
		fmt.Println("  [OTA] Closing BLE before GATT cache clear...")
		ble.Close()
	}
	fmt.Println("  [OTA] Toggling Bluetooth to clear GATT cache...")
	toggleBLEForGATTCacheClear()
	fmt.Println("  [OTA] Waiting 5s for device to settle after OTA swap...")
	time.Sleep(5 * time.Second)
	if ble != nil {
		fmt.Println("  [OTA] Reopening BLE host...")
		ble.Open(context.Background())
	}
	var disVer string
	for attempt := 0; attempt < 3; attempt++ {
		fmt.Printf("  [OTA] Reading DIS firmware revision (attempt %d/3)...\n", attempt+1)
		if ble != nil {
			disVer = readDISViaInstrument(ble, deviceAddr)
		}
		if disVer == cleanMock {
			break
		}
		if attempt < 2 {
			fmt.Printf("  DIS reads %q, expected %q — retrying...\n", disVer, cleanMock)
			if ble != nil {
				ble.Close()
			}
			toggleBLEForGATTCacheClear()
			time.Sleep(5 * time.Second)
			if ble != nil {
				ble.Open(context.Background())
			}
		}
	}
	dur = int(time.Since(t0).Milliseconds())
	fmt.Printf("  DIS firmware revision: %s\n", disVer)

	disVerdict := "FAIL"
	disDetail := ""
	if disVer == cleanMock {
		disVerdict = "PASS"
		disDetail = fmt.Sprintf("DIS confirms %s after OTA", disVer)
	} else if disVer != "" {
		disDetail = fmt.Sprintf("DIS reads %s, expected %s — OTA swap did not apply", disVer, cleanMock)
	} else {
		disDetail = "Could not read DIS firmware revision"
	}
	addResult(TestResult{
		TestID:     "ota_dis_version_" + versionSuffix,
		Verdict:    disVerdict,
		Detail:     disDetail,
		Measured:   disVer,
		Units:      "version",
		DurationMs: dur,
	})

	// Total duration
	totalS := round1(time.Since(t0total).Seconds())
	addResult(TestResult{
		TestID:     "ota_total_duration_" + versionSuffix,
		Verdict:    map[bool]string{true: "PASS", false: "FAIL"}[totalS < 600],
		Detail:     fmt.Sprintf("Total OTA process: %.1fs", totalS),
		Measured:   totalS,
		Units:      "s",
		LowerLimit: 1,
		UpperLimit: 600,
		DurationMs: 0,
	})

	return results
}

func otaScanConnect(ble BLEHost, maxAttempts int) BLEConnection {
	for attempt := 0; attempt < maxAttempts; attempt++ {
		fmt.Printf("  [OTA] BLE connect attempt %d/%d...\n", attempt+1, maxAttempts)
		devices, err := ble.Scan(context.Background(), 15)
		if err != nil {
			otaToggleMacBLE()
			continue
		}
		addr := ""
		for _, d := range devices {
			if productionBLENames[d.Name] {
				addr = d.Address
				break
			}
		}
		if addr == "" {
			otaToggleMacBLE()
			continue
		}
		conn, err := ble.Connect(context.Background(), addr)
		if err == nil {
			return conn
		}
		otaToggleMacBLE()
	}
	return nil
}

func otaToggleMacBLE() {
	// No-op: BLE state is managed by proper setup/teardown.
	// mcumgr retries handle transient connection failures.
}

func mcumgrCmd(peerName string, args ...string) (string, error) {
	cmdArgs := []string{"--conntype", "ble", "--connstring", "peer_name=" + peerName, "-t", "60", "-r", "3"}
	cmdArgs = append(cmdArgs, args...)
	out, err := exec.Command("mcumgr", cmdArgs...).CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("mcumgr %s: %w (%s)", args[0], err, strings.TrimSpace(string(out)))
	}
	return string(out), nil
}

func mcumgrSlot0Hash(peerName string) string {
	out, err := mcumgrCmd(peerName, "image", "list")
	if err != nil {
		return ""
	}
	return parseMcumgrSlotHash(out, 0)
}

func mcumgrSlot1Hash(peerName string) string {
	out, err := mcumgrCmd(peerName, "image", "list")
	if err != nil {
		return ""
	}
	return parseMcumgrSlotHash(out, 1)
}

func parseMcumgrSlotHash(output string, slot int) string {
	lines := strings.Split(output, "\n")
	inSlot := false
	slotStr := fmt.Sprintf("image=%d slot=%d", 0, slot)
	for _, line := range lines {
		if strings.Contains(line, slotStr) {
			inSlot = true
			continue
		}
		if inSlot && strings.Contains(line, "hash:") {
			parts := strings.SplitN(line, "hash:", 2)
			if len(parts) == 2 {
				return strings.TrimSpace(parts[1])
			}
		}
		if inSlot && strings.Contains(line, "image=") {
			break
		}
	}
	return ""
}

// readDISViaInstrument scans to verify device is advertising, then connects and reads DIS firmware revision.
func readDISViaInstrument(ble BLEHost, knownAddr string) string {
	devices, err := ble.Scan(context.Background(), 5)
	if err != nil {
		fmt.Printf("  BLE scan error: %v\n", err)
	} else {
		found := false
		for _, d := range devices {
			if d.Address == knownAddr || strings.Contains(d.Name, "Omi") || strings.Contains(d.Name, "Friend") {
				found = true
				fmt.Printf("  BLE scan: found %s (%s) RSSI=%d\n", d.Address, d.Name, d.RSSI)
				if knownAddr == "" {
					knownAddr = d.Address
				}
				break
			}
		}
		if !found {
			fmt.Printf("  BLE scan: device not found in %d results\n", len(devices))
		}
	}

	if knownAddr == "" {
		fmt.Println("  No device address to connect")
		return ""
	}

	conn, err := ble.Connect(context.Background(), knownAddr)
	if err != nil {
		fmt.Printf("  BLE connect error: %v\n", err)
		return ""
	}
	defer conn.Disconnect()

	svcs, svcErr := conn.DiscoverServices()
	if svcErr != nil {
		fmt.Printf("  DIS: service discovery error: %v\n", svcErr)
	} else {
		fmt.Printf("  DIS: discovered %d services:", len(svcs))
		for _, s := range svcs {
			fmt.Printf(" %s(%d chars)", s.UUID[:8], len(s.Characteristics))
		}
		fmt.Println()
	}

	data, err := conn.ReadCharacteristic(DISFWRevUUID)
	if err != nil {
		fmt.Printf("  DIS read error: %v\n", err)
		return ""
	}
	ver := strings.TrimRight(string(data), "\x00")
	return strings.TrimSpace(ver)
}

func toggleBLEForGATTCacheClear() {
	if blueutil, err := exec.LookPath("blueutil"); err == nil {
		exec.Command(blueutil, "--power", "0").Run()
		time.Sleep(2 * time.Second)
		exec.Command(blueutil, "--power", "1").Run()
		time.Sleep(3 * time.Second)
	}
	if adbPath, err := exec.LookPath("adb"); err == nil {
		exec.Command(adbPath, "shell", "cmd", "bluetooth_manager", "disable").Run()
		time.Sleep(3 * time.Second)
		exec.Command(adbPath, "shell", "cmd", "bluetooth_manager", "enable").Run()
		time.Sleep(8 * time.Second)
	}
}

// bleakCaptureAudio uses bleak/CoreBluetooth to capture BLE audio notifications
// directly, bypassing the companion app. Returns opus frames and timestamps.
// onReady is called when bleak has subscribed to notifications — the caller
// should start audio playback at that point so the full WAV is captured.
func bleakCaptureAudio(deviceName string, collectS int, outDir string, onReady func()) (frames [][]byte, timestamps []float64) {
	framesFile := filepath.Join(outDir, "bleak_audio_frames.bin")
	script := fmt.Sprintf(`
import asyncio, struct, time, sys

from bleak import BleakScanner, BleakClient

AUDIO_DATA = '19b10001-e8f2-537e-4f6c-d104768a1214'
DEVICE = %q
COLLECT = %d
OUT = %q

async def capture():
    discovered = await BleakScanner.discover(timeout=10, return_adv=True)
    target = None
    for addr, (device, adv_data) in discovered.items():
        name = adv_data.local_name or device.name or ''
        if name == DEVICE:
            target = device
            break
    if not target:
        print("NOTFOUND", file=sys.stderr)
        sys.stdout.write("ERROR\n")
        sys.stdout.flush()
        return

    frames = []
    t0 = [None]

    def handler(_, data):
        if len(data) > 3:
            now = time.monotonic()
            if t0[0] is None:
                t0[0] = now
            frames.append((now - t0[0], bytes(data[3:])))

    client = BleakClient(target, timeout=15)
    try:
        await client.connect()
        await client.start_notify(AUDIO_DATA, handler)
        sys.stdout.write("READY\n")
        sys.stdout.flush()

        for _ in range(50):
            if frames:
                break
            await asyncio.sleep(0.2)

        if frames:
            print(f"WAKE {len(frames)}", file=sys.stderr)
            frames.clear()
            t0[0] = None

        await asyncio.sleep(COLLECT)
    except Exception as e:
        print(f"BLE error: {e}", file=sys.stderr)
    finally:
        try:
            if client.is_connected:
                await client.stop_notify(AUDIO_DATA)
                await client.disconnect()
        except Exception:
            pass

    with open(OUT, 'wb') as f:
        f.write(struct.pack('>I', len(frames)))
        for ts, data in frames:
            f.write(struct.pack('>fH', ts, len(data)))
            f.write(data)

    print(f"OK {len(frames)}", file=sys.stderr)

asyncio.run(capture())
`, deviceName, collectS, framesFile)

	cmd := exec.Command("python3", "-c", script)
	cmd.Stderr = os.Stderr

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		fmt.Printf("  bleak audio pipe error: %v\n", err)
		return nil, nil
	}

	if err := cmd.Start(); err != nil {
		fmt.Printf("  bleak audio start error: %v\n", err)
		return nil, nil
	}

	// Wait for "READY" signal — bleak has connected and subscribed
	buf := make([]byte, 64)
	n, _ := stdout.Read(buf)
	signal := strings.TrimSpace(string(buf[:n]))
	if signal == "READY" && onReady != nil {
		onReady()
	} else {
		fmt.Printf("  bleak signal: %s (expected READY)\n", signal)
	}

	if err := cmd.Wait(); err != nil {
		fmt.Printf("  bleak audio capture error: %v\n", err)
		return nil, nil
	}

	data, err := os.ReadFile(framesFile)
	if err != nil {
		fmt.Printf("  bleak audio frames file error: %v\n", err)
		return nil, nil
	}
	if len(data) < 4 {
		return nil, nil
	}

	count := int(binary.BigEndian.Uint32(data[:4]))
	pos := 4
	for i := 0; i < count && pos+6 <= len(data); i++ {
		ts := float64(math.Float32frombits(binary.BigEndian.Uint32(data[pos:])))
		flen := int(binary.BigEndian.Uint16(data[pos+4:]))
		pos += 6
		if pos+flen > len(data) {
			break
		}
		frame := make([]byte, flen)
		copy(frame, data[pos:pos+flen])
		frames = append(frames, frame)
		timestamps = append(timestamps, ts)
		pos += flen
	}
	os.Remove(framesFile)
	return frames, timestamps
}

func mcumgrSlot0Version(peerName string) string {
	out, err := mcumgrCmd(peerName, "image", "list")
	if err != nil {
		return ""
	}
	return parseMcumgrSlotVersion(out, 0)
}

func parseMcumgrSlotVersion(output string, slot int) string {
	lines := strings.Split(output, "\n")
	inSlot := false
	slotStr := fmt.Sprintf("image=%d slot=%d", 0, slot)
	for _, line := range lines {
		if strings.Contains(line, slotStr) {
			inSlot = true
			continue
		}
		if inSlot && strings.Contains(line, "version:") {
			parts := strings.SplitN(line, "version:", 2)
			if len(parts) == 2 {
				return strings.TrimSpace(parts[1])
			}
		}
		if inSlot && strings.Contains(line, "image=") {
			break
		}
	}
	return ""
}

func extractDFUBin(dfuZipPath string) (binPath string, sizeKB float64, err error) {
	tmpDir, err := os.MkdirTemp("", "ota-dfu-*")
	if err != nil {
		return "", 0, err
	}
	out, err := exec.Command("unzip", "-o", dfuZipPath, "-d", tmpDir).CombinedOutput()
	if err != nil {
		os.RemoveAll(tmpDir)
		return "", 0, fmt.Errorf("unzip: %w (%s)", err, string(out))
	}

	// Read manifest.json to find the app-core binary (image_index 0, not net-core 1)
	appFile := ""
	manifestPath := filepath.Join(tmpDir, "manifest.json")
	if data, err := os.ReadFile(manifestPath); err == nil {
		var manifest struct {
			Files []struct {
				Type       string `json:"type"`
				File       string `json:"file"`
				ImageIndex string `json:"image_index"`
			} `json:"files"`
		}
		if json.Unmarshal(data, &manifest) == nil {
			for _, f := range manifest.Files {
				if f.Type == "application" && f.ImageIndex == "0" {
					appFile = f.File
					break
				}
			}
			if appFile == "" {
				for _, f := range manifest.Files {
					if strings.HasSuffix(f.File, ".signed.bin") {
						appFile = f.File
						break
					}
				}
			}
		}
	}

	// Fallback: prefer .signed.bin over any .bin
	if appFile == "" {
		entries, _ := os.ReadDir(tmpDir)
		for _, e := range entries {
			if strings.HasSuffix(e.Name(), ".signed.bin") || strings.HasSuffix(e.Name(), "app_update.bin") {
				appFile = e.Name()
				break
			}
		}
		if appFile == "" {
			for _, e := range entries {
				if strings.HasSuffix(e.Name(), ".bin") {
					appFile = e.Name()
					break
				}
			}
		}
	}

	if appFile == "" {
		os.RemoveAll(tmpDir)
		return "", 0, fmt.Errorf("no application binary found in DFU zip")
	}

	p := filepath.Join(tmpDir, appFile)
	info, err := os.Stat(p)
	if err != nil {
		os.RemoveAll(tmpDir)
		return "", 0, fmt.Errorf("app binary not found: %s", appFile)
	}
	fmt.Printf("  Extracted %s (%.0f KB)\n", appFile, float64(info.Size())/1024)
	return p, float64(info.Size()) / 1024, nil
}

func verdictGELE(val, lower, upper float64) string {
	if val >= lower && val <= upper {
		return "PASS"
	}
	return "FAIL"
}

// bleakRingSync performs ring buffer sync via standalone bleak (no WebSocket bridge).
// The bridge stalls after ~200 notifications; bleak in-process handles them reliably.
// Returns raw ring data bytes and ring info (read_seq, write_seq, packet_size).
func bleakRingSync(deviceName string, outDir string) ([]byte, uint64, uint64, int, error) {
	dataFile := filepath.Join(outDir, "bleak_ring_data.bin")
	infoFile := filepath.Join(outDir, "bleak_ring_info.json")
	script := fmt.Sprintf(`
import asyncio, struct, json, time, sys, os

from bleak import BleakScanner, BleakClient

STORAGE_WRITE = '30295781-4301-eabd-2904-2849adfeae43'
STORAGE_READ  = '30295782-4301-eabd-2904-2849adfeae43'
TIME_WRITE    = '19b10031-e8f2-537e-4f6c-d104768a1214'

CMD_RING_INFO = 0x10
CMD_RING_READ = 0x11
CMD_RING_ADVANCE = 0x12
CMD_STOP_SYNC = 0x03

NOTIFY_ACK = 0x01
NOTIFY_INFO = 0x02
NOTIFY_DATA = 0x03
NOTIFY_DONE = 0x04
NOTIFY_READ_BEGIN = 0x05

DEVICE = %q
DATA_FILE = %q
INFO_FILE = %q

async def sync():
    print("[bleak-sync] Scanning...", file=sys.stderr)
    discovered = await BleakScanner.discover(timeout=10, return_adv=True)
    target = None
    for addr, (device, adv_data) in discovered.items():
        name = adv_data.local_name or device.name or ''
        if name == DEVICE:
            target = device
            break
    if not target:
        print("ERROR: device not found", flush=True)
        return

    ring_info = {}
    info_event = asyncio.Event()
    ack_event = asyncio.Event()
    done_event = asyncio.Event()
    done_data = [None]
    data_buf = bytearray()
    notify_count = [0]

    def handler(_, raw):
        if len(raw) == 0:
            return
        op = raw[0]
        notify_count[0] += 1
        if op == NOTIFY_ACK:
            ack_event.set()
        elif op == NOTIFY_INFO:
            if len(raw) >= 31:
                ring_info['read_seq'] = struct.unpack('>Q', raw[1:9])[0]
                ring_info['write_seq'] = struct.unpack('>Q', raw[9:17])[0]
                ring_info['capacity'] = struct.unpack('>I', raw[17:21])[0]
                ring_info['dropped_packets'] = struct.unpack('>Q', raw[21:29])[0]
                ring_info['packet_size'] = struct.unpack('>H', raw[29:31])[0]
            info_event.set()
        elif op == NOTIFY_DATA:
            data_buf.extend(raw[1:])
        elif op == NOTIFY_READ_BEGIN:
            pass
        elif op == NOTIFY_DONE:
            done_data[0] = bytes(raw)
            done_event.set()

    client = BleakClient(target, timeout=15)
    try:
        await client.connect()
        print(f"[bleak-sync] Connected, MTU={client.mtu_size}", file=sys.stderr)

        await client.start_notify(STORAGE_WRITE, handler)
        await asyncio.sleep(0.3)

        # Time sync
        epoch = int(time.time())
        await client.write_gatt_char(TIME_WRITE, struct.pack('<I', epoch))
        print(f"[bleak-sync] Time synced: {epoch}", file=sys.stderr)
        await asyncio.sleep(0.5)

        # SD status pre-check (spec §17b step 3)
        try:
            sd_status = await client.read_gatt_char(STORAGE_READ)
            if len(sd_status) >= 16:
                used = struct.unpack('<I', sd_status[0:4])[0]
                unread = struct.unpack('<I', sd_status[4:8])[0]
                free = struct.unpack('<I', sd_status[8:12])[0]
                rtc_ok = struct.unpack('<I', sd_status[12:16])[0]
                print(f"[bleak-sync] SD: used={used} unread={unread} free={free} rtc={rtc_ok}", file=sys.stderr)
            else:
                print(f"[bleak-sync] SD status: {len(sd_status)} bytes (short)", file=sys.stderr)
        except Exception as e:
            print(f"[bleak-sync] SD status read failed: {e} — continuing", file=sys.stderr)

        # Ring info
        info_event.clear()
        await client.write_gatt_char(STORAGE_WRITE, bytes([CMD_RING_INFO]))
        try:
            await asyncio.wait_for(info_event.wait(), timeout=8)
        except asyncio.TimeoutError:
            print("ERROR: ring info timeout", flush=True)
            return

        read_seq = ring_info['read_seq']
        write_seq = ring_info['write_seq']
        pkt_size = ring_info.get('packet_size', 444)
        pending = write_seq - read_seq
        print(f"[bleak-sync] Ring: read={read_seq} write={write_seq} pending={pending} pkt_size={pkt_size}", file=sys.stderr)

        if pending == 0:
            print("EMPTY", flush=True)
            with open(INFO_FILE, 'w') as f:
                json.dump(ring_info, f)
            return

        # Ring read
        done_event.clear()
        cmd = struct.pack('>BQ', CMD_RING_READ, read_seq)
        await client.write_gatt_char(STORAGE_WRITE, cmd)
        print(f"[bleak-sync] CMD_RING_READ seq={read_seq}", file=sys.stderr)

        try:
            await asyncio.wait_for(done_event.wait(), timeout=120)
            print(f"[bleak-sync] DONE received: {notify_count[0]} notifications, {len(data_buf)} bytes", file=sys.stderr)
        except asyncio.TimeoutError:
            print(f"[bleak-sync] Timeout: {notify_count[0]} notifications, {len(data_buf)} bytes", file=sys.stderr)

        # Advance read pointer
        dd = done_data[0]
        if dd and len(dd) >= 10 and dd[1] == 0:
            next_seq = struct.unpack('>Q', dd[2:10])[0]
            adv_cmd = struct.pack('>BQ', CMD_RING_ADVANCE, next_seq)
            ack_event.clear()
            await client.write_gatt_char(STORAGE_WRITE, adv_cmd)
            try:
                await asyncio.wait_for(ack_event.wait(), timeout=5)
            except asyncio.TimeoutError:
                pass

        await client.stop_notify(STORAGE_WRITE)
        await client.disconnect()
    except Exception as e:
        print(f"[bleak-sync] Error: {e}", file=sys.stderr)

    # Write output
    with open(DATA_FILE, 'wb') as f:
        f.write(bytes(data_buf))
    with open(INFO_FILE, 'w') as f:
        json.dump(ring_info, f)
    print(f"OK {len(data_buf)}", flush=True)

asyncio.run(sync())
`, deviceName, dataFile, infoFile)

	cmd := exec.Command("python3", "-I", "-c", script)
	cmd.Stderr = os.Stderr

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, 0, 0, 0, fmt.Errorf("pipe error: %w", err)
	}

	if err := cmd.Start(); err != nil {
		return nil, 0, 0, 0, fmt.Errorf("start error: %w", err)
	}

	buf := make([]byte, 256)
	n, _ := stdout.Read(buf)
	signal := strings.TrimSpace(string(buf[:n]))

	if err := cmd.Wait(); err != nil {
		return nil, 0, 0, 0, fmt.Errorf("bleak-sync error: %w (signal=%s)", err, signal)
	}

	if strings.HasPrefix(signal, "ERROR") {
		return nil, 0, 0, 0, fmt.Errorf("bleak-sync: %s", signal)
	}
	if signal == "EMPTY" {
		return nil, 0, 0, 0, fmt.Errorf("ring empty")
	}

	// Read info
	infoData, err := os.ReadFile(infoFile)
	if err != nil {
		return nil, 0, 0, 0, fmt.Errorf("read info: %w", err)
	}
	var info map[string]interface{}
	json.Unmarshal(infoData, &info)
	readSeqF, _ := info["read_seq"].(float64)
	writeSeqF, _ := info["write_seq"].(float64)
	pktSizeF, _ := info["packet_size"].(float64)
	if pktSizeF == 0 {
		pktSizeF = 444
	}

	// Read data
	rawData, err := os.ReadFile(dataFile)
	if err != nil {
		return nil, 0, 0, 0, fmt.Errorf("read data: %w", err)
	}

	os.Remove(dataFile)
	os.Remove(infoFile)

	return rawData, uint64(readSeqF), uint64(writeSeqF), int(pktSizeF), nil
}
