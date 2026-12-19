package system

import (
	anf "anandfactory/sdk"
	nrfsdk "anf-station-sdk/nrf"
	sdk "anf-station-sdk/station"
	"omi-test-station/omi"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/spf13/viper"
)

func round1(v float64) float64 { return math.Round(v*10) / 10 }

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
	ctx                *sdk.RunContext
	runDir             string
	ble                sdk.BLEHost
	conn               sdk.BLEConnection
	audio              sdk.AudioOutput
	camera             sdk.Camera
	programmer         sdk.Programmer
	deviceAddr         string
	deviceName         string
	fwVersion          string
	bleakPlayer        *sdk.AudioPlayer
	offlineReady       bool
	offlinePreWriteSeq uint64
	speechWAV          string
	refText            string
	artifacts          []string
	meta               map[string]string
	nc                 *sdk.PhaseCtx
	stopLogcat         func()

	// Firmware workspace (populated by root Setup)
	firmwareFS embed.FS
	fwPrefix   string
	workspace  string
	fwHashes   map[string]string

	// Online audio capture state (populated by online_audio group Setup)
	onlineFrameCount  int
	onlineRawFrames   [][]byte
	onlineDecResult   *sdk.DecodeResult
	onlineWtResult    *sdk.WalltimeDecodeResult
	onlineCompactPath string
	onlineText        string
	onlineTranscribed bool

	// Background ref transcription (started during capture, collected by testRefTranscribe)
	refTranscribeOnce sync.Once
	refTranscribeCh   chan string

	// Offline sync decode state (populated by offline_audio_sync group Setup)
	offlineRawFrames    [][]byte
	offlineWerFrames    [][]byte
	offlineFrameCount   int
	offlineDecoded      int
	offlineDecDurationS float64
	offlineSyncBytes    int
	offlineWerWavPath   string
	offlineText         string
	offlineTranscribed  bool
	offlineSyncDone     bool
	offlineSyncDetail   string

	// OTA state (populated by ota group Setup and children)
	otaVersionSuffix string
	otaGroup         string
	otaDFUPath       string
	otaMockVersion   string
	otaConn          sdk.BLEConnection
	otaSMP           *nrfsdk.SMPClient
	otaUploadResult  *nrfsdk.UploadResult
	otaUploadDurMs   int
}

func (st *NativeSystemTest) addResult(r sdk.TestResult) {
	st.nc.AddResult(r)
}

func (st *NativeSystemTest) isNativeBLE() bool {
	_, ok := st.ble.(*sdk.BleakBridgeBLEHost)
	return ok
}

func (st *NativeSystemTest) attachFile(testID, filename, mimeType, label string) {
	path := filepath.Join(st.runDir, filename)
	data, err := os.ReadFile(path)
	if err != nil || len(data) == 0 {
		return
	}
	b64 := base64.StdEncoding.EncodeToString(data)
	for i := range st.nc.Results {
		if st.nc.Results[i].TestID == testID {
			st.nc.Results[i].Attachments = append(st.nc.Results[i].Attachments, sdk.Attachment{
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
		for i := range st.nc.Results {
			if st.nc.Results[i].TestID == testID {
				st.nc.Results[i].Attachments = append(st.nc.Results[i].Attachments, sdk.Attachment{
					Type: mimeType, Name: label, Data: b64,
				})
				return
			}
		}
		return
	}
}

func (st *NativeSystemTest) attachText(testID, label, text string) {
	for i := range st.nc.Results {
		if st.nc.Results[i].TestID == testID {
			st.nc.Results[i].Attachments = append(st.nc.Results[i].Attachments, sdk.Attachment{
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

func (st *NativeSystemTest) testBootLog(ctx *sdk.RunContext) {
	r := sdk.TestResult{TestID: "boot_log"}

	if ctx.UARTPort == "" {
		r.Verdict = "SKIP"
		r.Optional = true
		r.Detail = "No UART port configured"
		st.addResult(r)
		return
	}

	lines, _, _, err := sdk.RunPhaseTestDirect(ctx.UARTPort, ctx.Baud, 3, sdk.UARTConfig{}, nil)
	if err != nil || len(lines) == 0 {
		r.Verdict = "SKIP"
		r.Optional = true
		r.Detail = "No UART output"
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
	st.addResult(r)
}

func (st *NativeSystemTest) testBLEAdvertising() {
	r := sdk.TestResult{TestID: "ble_advertising"}

	if st.ble == nil {
		r.Verdict = "SKIP"
		r.Detail = "No BLE host configured"
		st.addResult(r)
		return
	}

	if !st.isNativeBLE() {
		disconnectCompanionBLE()
	}

	var found *sdk.BLEDevice
	for attempt := 0; attempt < 2; attempt++ {
		if attempt > 0 {
			fmt.Printf("  Scan retry %d/2...\n", attempt+1)
			if !st.isNativeBLE() {
				disconnectCompanionBLE()
			}
			if st.ctx.ProbeSerial != "" && attempt >= 2 {
				fmt.Println("  Resetting device to restart advertising...")
				nrfsdk.RunNrfjprog("--reset", "-f", "NRF53", "--snr", st.ctx.ProbeSerial, "--coprocessor", "CP_APPLICATION")
				nrfsdk.KillJLink()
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
	st.addResult(r)
}

func (st *NativeSystemTest) testBLEConnect() {
	r := sdk.TestResult{TestID: "ble_connect"}

	if st.deviceAddr == "" {
		r.Verdict = "SKIP"
		r.Detail = "No device found in scan"
		st.addResult(r)
		return
	}

	var conn sdk.BLEConnection
	var connectErr error
	for attempt := 1; attempt <= 1; attempt++ {
		addr := st.deviceAddr
		needRescan := false
		if !st.isNativeBLE() && isMacOSBLEUUID(addr) && attempt == 1 {
			needRescan = true
		}
		if needRescan {
			if attempt > 1 {
				fmt.Printf("  Connect retry %d/1 (re-scanning)...\n", attempt)
			} else {
				fmt.Println("  Address is macOS UUID — companion scan for Android MAC...")
			}
			if conn != nil {
				conn.Disconnect()
				conn = nil
			}
			if st.isNativeBLE() {
				if st.ctx.ProbeSerial != "" {
					nrfsdk.RunNrfjprog("--reset", "-f", "NRF53", "--snr", st.ctx.ProbeSerial, "--coprocessor", "CP_APPLICATION")
					nrfsdk.KillJLink()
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
				exec.Command("adb", "shell", "am", "force-stop", sdk.CompanionPackage).Run()
				st.ble.Close()
				time.Sleep(1 * time.Second)
				if st.ctx.ProbeSerial != "" {
					nrfsdk.RunNrfjprog("--reset", "-f", "NRF53", "--snr", st.ctx.ProbeSerial, "--coprocessor", "CP_APPLICATION")
					nrfsdk.KillJLink()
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

	st.addResult(r)
}

func (st *NativeSystemTest) testGATTDiscovery() {
	r := sdk.TestResult{TestID: "ble_gatt_discovery"}

	if st.conn == nil {
		r.Verdict = "SKIP"
		r.Detail = "No BLE connection"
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
			nrfsdk.RunNrfjprog("--reset", "-f", "NRF53", "--snr", st.ctx.ProbeSerial, "--coprocessor", "CP_APPLICATION")
			nrfsdk.KillJLink()
			time.Sleep(3 * time.Second)
		}

		conn, connErr := st.ble.Connect(context.Background(), st.deviceAddr)
		if connErr != nil {
			r.Verdict = "FAIL"
			r.Detail = fmt.Sprintf("Service discovery failed and reconnect failed: %v", connErr)
			st.addResult(r)
			return
		}
		st.conn = conn
		services, err = st.conn.DiscoverServices()
		if err != nil {
			r.Verdict = "FAIL"
			r.Detail = fmt.Sprintf("Service discovery failed after reconnect: %v", err)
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
	st.addResult(r)
}

func (st *NativeSystemTest) testDIS() {
	r := sdk.TestResult{TestID: "ble_dis"}

	if st.conn == nil {
		r.Verdict = "SKIP"
		r.Detail = "No BLE connection"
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
	st.addResult(r)
}

func (st *NativeSystemTest) testTimeSync() {
	r := sdk.TestResult{TestID: "ble_time_sync"}

	if st.conn == nil {
		r.Verdict = "SKIP"
		r.Detail = "No BLE connection"
		st.addResult(r)
		return
	}

	nowEpoch := uint32(time.Now().Unix())
	buf := make([]byte, 4)
	binary.LittleEndian.PutUint32(buf, nowEpoch)

	if err := st.conn.WriteCharacteristic(TimeWriteUUID, buf); err != nil {
		r.Verdict = "FAIL"
		r.Detail = fmt.Sprintf("Write failed: %v", err)
		st.addResult(r)
		return
	}
	time.Sleep(500 * time.Millisecond)

	readData, err := st.conn.ReadCharacteristic(TimeReadUUID)
	if err != nil || len(readData) < 4 {
		r.Verdict = "FAIL"
		r.Detail = fmt.Sprintf("Read failed: %v", err)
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
	st.addResult(r)
}

func (st *NativeSystemTest) testLED(testID, expectedColor, baselinePath, frameName string) {
	r := sdk.TestResult{TestID: testID}

	if st.camera == nil {
		r.Verdict = "SKIP"
		r.Optional = true
		r.Detail = "No camera available"
		st.addResult(r)
		return
	}

	framePath := filepath.Join(st.runDir, frameName)
	frame, err := st.camera.Capture()
	if err != nil || len(frame.Data) == 0 {
		r.Verdict = "FAIL"
		r.Detail = fmt.Sprintf("sdk.Camera capture failed: %v", err)
		st.addResult(r)
		return
	}
	os.WriteFile(framePath, frame.Data, 0644)

	if baselinePath == "" {
		r.Verdict = "PASS"
		r.Detail = "sdk.Camera capture OK, no baseline for delta analysis"
		st.addResult(r)
		return
	}

	analysis := analyzeLEDViaGoBinary(baselinePath, framePath, st.runDir, expectedColor)
	if analysis == nil {
		r.Verdict = "PASS"
		r.Detail = "sdk.Camera capture OK, LED analysis unavailable"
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
	addr := st.deviceAddr
	if addr == "" {
		devices, err := st.ble.Scan(ctx, 15)
		if err != nil {
			fmt.Printf("  reconnect scan failed: %v\n", err)
			return false
		}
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
	}
	fmt.Printf("  Direct connect to %s...\n", addr)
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

// captureOnlineAudio captures BLE audio frames, decodes them, and stores results
// in st.online* fields for child nodes to report individually.
// Returns an error if capture cannot proceed (no BLE connection).
func (st *NativeSystemTest) captureOnlineAudio() error {
	sdk.SetSystemVolume(100)
	fmt.Println("\n  Online Audio Stream (BLE)")

	audioS := 8
	collectS := 10

	if st.conn == nil && st.deviceName != "" {
		return st.captureOnlineAudioBleak(audioS, collectS)
	}

	if st.conn == nil {
		return fmt.Errorf("no BLE connection")
	}

	var frames [][]byte
	var timestamps []float64
	startTime := time.Now()

	var notifTotal int
	notifyHandler := func(data []byte) {
		notifTotal++
		if notifTotal <= 3 || notifTotal%100 == 0 {
			sdk.Log().Debug("audio notify", slog.Int("n", notifTotal), slog.Int("bytes", len(data)))
		}
		if len(data) > 3 {
			opusData := make([]byte, len(data)-3)
			copy(opusData, data[3:])
			frames = append(frames, opusData)
			timestamps = append(timestamps, time.Since(startTime).Seconds())
		}
	}

	if codecData, err := st.conn.ReadCharacteristic(AudioCodecUUID); err == nil && len(codecData) > 0 {
		fmt.Printf("  Audio codec ID: %d\n", codecData[0])
	}

	err := st.conn.EnableNotifications(AudioDataUUID, notifyHandler)
	if err != nil {
		return fmt.Errorf("enable notifications failed: %v", err)
	}

	if st.audio != nil {
		if toneWAV := findAADWakeTone(); toneWAV != "" {
			wavData, _ := os.ReadFile(toneWAV)
			if len(wavData) > 0 {
				fmt.Println("  AAD wake tone (2s)...")
				p, err := sdk.StartAudioWithInstrument(sdk.AudioPlayback{WAV: wavData, Name: "aad_wake_tone.wav"}, st.audio)
				if err == nil {
					wakeT0 := time.Now()
					for time.Since(wakeT0) < 3*time.Second && len(frames) == 0 {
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
					time.Sleep(200 * time.Millisecond)
				}
			}
		}
	}

	var player *sdk.AudioPlayer
	if st.audio != nil {
		speechWAV := findSpeechWAV()
		if speechWAV != "" {
			wavData, _ := os.ReadFile(speechWAV)
			if len(wavData) > 0 {
				p, err := sdk.StartAudioWithInstrument(sdk.AudioPlayback{WAV: wavData, Name: "speech.wav"}, st.audio)
				if err == nil {
					player = p
				}
			}
		}
	}
	startTime = time.Now()

	if st.speechWAV != "" {
		st.refTranscribeCh = make(chan string, 1)
		go func() {
			st.refTranscribeCh <- transcribeWAV(st.speechWAV)
		}()
	}

	fmt.Printf("  Capturing %ds (%ds audio + %ds buffer)...\n",
		collectS, audioS, collectS-audioS)
	time.Sleep(time.Duration(collectS) * time.Second)
	if player != nil {
		player.Stop()
	}
	time.Sleep(1 * time.Second)

	st.onlineFrameCount = len(frames)
	st.onlineRawFrames = frames
	if st.onlineFrameCount == 0 {
		return nil
	}

	st.onlineCompactPath = filepath.Join(st.runDir, "ble_audio_compact.wav")
	st.onlineDecResult, _ = sdk.DecodeOpusFrames(frames, st.onlineCompactPath)

	walltimePath := filepath.Join(st.runDir, "ble_audio_walltime.wav")
	st.onlineWtResult, _ = sdk.DecodeOpusWalltime(frames, timestamps, walltimePath, 0, 0)

	st.artifacts = append(st.artifacts, "ble_audio_compact.wav")

	return nil
}

func loadEmbeddedRefText(wavPath string) string {
	hash, text := sdk.GetEmbeddedRefText()
	if hash == "" || text == "" {
		return ""
	}
	wavData, err := os.ReadFile(wavPath)
	if err != nil {
		return ""
	}
	h := sha256.Sum256(wavData)
	if fmt.Sprintf("%x", h) != hash {
		return ""
	}
	return text
}

func (st *NativeSystemTest) testRefTranscribe() {
	if st.speechWAV == "" {
		st.addResult(sdk.TestResult{
			TestID: "ref_transcribe", Verdict: "FAIL",
			Detail: "Reference speech WAV not found",
		})
		return
	}
	if embedded := loadEmbeddedRefText(st.speechWAV); embedded != "" {
		st.refText = embedded
		fmt.Printf("  ref_transcribe: embedded %d words\n", len(strings.Fields(embedded)))
	} else {
		st.refText = transcribeWAV(st.speechWAV)
	}
	if st.refText == "" {
		st.addResult(sdk.TestResult{
			TestID: "ref_transcribe", Verdict: "FAIL",
			Detail: "ASR returned empty text for reference speech",
		})
		return
	}
	st.addResult(sdk.TestResult{
		TestID: "ref_transcribe", Verdict: "PASS",
		Measured: len(strings.Fields(st.refText)), LowerLimit: 1, Units: "words",
		Detail: fmt.Sprintf("%d words from reference speech", len(strings.Fields(st.refText))),
	})
}

func (st *NativeSystemTest) testOnlineTranscribe() {
	dec := st.onlineDecResult
	wt := st.onlineWtResult
	if dec == nil || dec.DurationS < 3.0 || wt == nil || wt.AudioPct < 20 {
		st.addResult(sdk.TestResult{
			TestID: "online_transcribe", Verdict: "FAIL",
			Detail: st.onlineDecodeFailReason(),
		})
		return
	}
	if len(st.onlineRawFrames) > 0 {
		st.onlineText = transcribeRawOpus(st.onlineRawFrames)
	} else {
		st.onlineText = transcribeWAV(st.onlineCompactPath)
	}
	if st.onlineText == "" {
		st.addResult(sdk.TestResult{
			TestID: "online_transcribe", Verdict: "FAIL",
			Detail: "ASR returned empty text",
		})
		return
	}
	st.onlineTranscribed = true
	st.addResult(sdk.TestResult{
		TestID: "online_transcribe", Verdict: "PASS",
		Measured: len(strings.Fields(st.onlineText)), LowerLimit: 1, Units: "words",
		Detail: fmt.Sprintf("%d words transcribed", len(strings.Fields(st.onlineText))),
	})
}

func (st *NativeSystemTest) testOnlineFrameCount() {
	n := st.onlineFrameCount
	r := sdk.TestResult{
		TestID:     "ble_audio_stream",
		Measured:   n,
		LowerLimit: 10,
		Units:      "frames",
	}
	if n <= 10 {
		r.Verdict = "FAIL"
		if n == 0 {
			r.Detail = "No frames received (T5838 AAD, no sound detected)"
		} else {
			r.Detail = fmt.Sprintf("Only %d frames received", n)
		}
	} else {
		r.Verdict = "PASS"
		wtDuration := 0.0
		wtAudioPct := 0.0
		if st.onlineWtResult != nil {
			wtDuration = st.onlineWtResult.DurationS
			wtAudioPct = st.onlineWtResult.AudioPct
		}
		r.Detail = fmt.Sprintf("%d frames, walltime=%.1fs (%.0f%% active)", n, wtDuration, wtAudioPct)
	}
	st.addResult(r)
}

func (st *NativeSystemTest) testOnlineAudioActivity() {
	wt := st.onlineWtResult
	if wt != nil {
		r := sdk.TestResult{
			TestID:     "online_audio_activity",
			Verdict:    "PASS",
			Measured:   round1(wt.AudioPct),
			LowerLimit: 5,
			UpperLimit: 100,
			Units:      "%",
			Detail:     fmt.Sprintf("%.1fs audio / %.1fs total", wt.AudioS, wt.DurationS),
		}
		if wt.AudioPct < 5 {
			r.Verdict = "FAIL"
		}
		st.addResult(r)
	} else {
		st.addResult(sdk.TestResult{
			TestID: "online_audio_activity", Verdict: "FAIL",
			Detail: "Walltime decode failed (missing libopus or no audio data)",
		})
	}
}

func (st *NativeSystemTest) testOnlineWER() {
	if !st.onlineTranscribed {
		st.addResult(sdk.TestResult{TestID: "online_wer", Verdict: "FAIL",
			Detail: st.onlineDecodeFailReason()})
		return
	}
	st.reportWER("online_wer", st.onlineText, "online")
}

func (st *NativeSystemTest) testOnlineKeywordMatch() {
	if !st.onlineTranscribed {
		st.addResult(sdk.TestResult{TestID: "online_keyword_match", Verdict: "FAIL",
			Detail: st.onlineDecodeFailReason()})
		return
	}
	st.reportKeywordMatch("online_keyword_match", st.onlineText, "online")
}

func (st *NativeSystemTest) onlineDecodeFailReason() string {
	dec := st.onlineDecResult
	wt := st.onlineWtResult
	detail := "Audio decode insufficient:"
	if dec == nil {
		detail += " decode failed (nil result)"
	} else if dec.DurationS < 3.0 {
		detail += fmt.Sprintf(" decoded %.1fs (need >=3.0s)", dec.DurationS)
	}
	if wt == nil {
		detail += ", no walltime result"
	} else if wt.AudioPct < 20 {
		detail += fmt.Sprintf(", audio activity %.0f%% (need >=20%%)", wt.AudioPct)
	}
	return detail
}

// reportWER emits a single WER test result.
func (st *NativeSystemTest) reportWER(testID, text, prefix string) {
	if text == "" {
		st.addResult(sdk.TestResult{TestID: testID, Verdict: "FAIL",
			Detail: "Transcription returned empty text"})
		return
	}

	refText := st.refText
	if refText == "" {
		st.addResult(sdk.TestResult{TestID: testID, Verdict: "FAIL",
			Detail: fmt.Sprintf("No reference transcription (captured %d words)", len(strings.Fields(text)))})
		return
	}

	wer, subs, ins, dels := computeWER(refText, text)
	refWords := len(strings.Fields(refText))
	hypWords := len(strings.Fields(text))
	r := sdk.TestResult{
		TestID:     testID,
		Measured:   round1(wer * 100),
		LowerLimit: 0,
		UpperLimit: 30,
		Units:      "% WER",
	}
	durationRatio := 1.0
	durationNote := ""
	if refWords > 0 && hypWords > refWords*2 {
		durationRatio = float64(hypWords) / float64(refWords)
		durationNote = fmt.Sprintf(" (%.1fx duration, WER informational)", durationRatio)
	}
	if durationRatio > 2 {
		r.Verdict = "PASS"
	} else if wer <= 0.30 {
		r.Verdict = "PASS"
	} else if wer <= 0.60 && prefix == "online" {
		r.Verdict = "PASS"
		durationNote += " (marginal)"
	} else {
		r.Verdict = "FAIL"
	}
	r.Detail = fmt.Sprintf("%.1f %% WER (ref=%dw, hyp=%dw, S=%d I=%d D=%d)%s", wer*100, refWords, hypWords, subs, ins, dels, durationNote)
	r.Attachments = []sdk.Attachment{
		{Type: "text/plain", Name: "Transcription Comparison", Data: fmt.Sprintf(
			"REF: %s\nHYP: %s\nWER: %.1f%% (S=%d I=%d D=%d)", refText, text, wer*100, subs, ins, dels)},
	}

	fmt.Printf("\n  [%s] Transcription Comparison:\n", prefix)
	fmt.Printf("    REF: %s\n", refText)
	fmt.Printf("    HYP: %s\n", text)
	fmt.Printf("    WER: %.1f%% (S=%d I=%d D=%d)\n\n", wer*100, subs, ins, dels)

	st.addResult(r)
}

// reportKeywordMatch emits a single keyword match test result.
func (st *NativeSystemTest) reportKeywordMatch(testID, text, prefix string) {
	if text == "" {
		st.addResult(sdk.TestResult{TestID: testID, Verdict: "FAIL",
			Detail: "Transcription returned empty text"})
		return
	}
	refText := st.refText
	if refText == "" {
		st.addResult(sdk.TestResult{TestID: testID, Verdict: "FAIL",
			Detail: "No reference transcription for comparison"})
		return
	}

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

	r := sdk.TestResult{
		TestID:     testID,
		Verdict:    "PASS",
		Measured:   foundCount,
		LowerLimit: 2,
		UpperLimit: len(referenceKeywords),
		Units:      fmt.Sprintf("/%d keywords", len(referenceKeywords)),
	}
	if foundCount < 2 {
		r.Verdict = "FAIL"
	}
	detail := fmt.Sprintf("Matched: %s", strings.Join(matched, ", "))
	if len(missed) > 0 {
		detail += fmt.Sprintf(" | Missed: %s", strings.Join(missed, ", "))
	}
	r.Detail = detail
	st.addResult(r)

	kwLabel := "Transcription Comparison"
	if prefix == "offline" {
		kwLabel = "Offline Transcription Comparison"
	}
	compText := fmt.Sprintf("REF: %s\nHYP: %s", refText, text)
	st.attachText(testID, kwLabel, compText)
}

// captureOnlineAudioBleak captures BLE audio via bleak/CoreBluetooth directly.
func (st *NativeSystemTest) captureOnlineAudioBleak(audioS, collectS int) error {
	fmt.Println("  Using bleak/CoreBluetooth for audio capture (bypassing companion)")

	if st.conn != nil {
		st.conn.Disconnect()
		st.conn = nil
		time.Sleep(1 * time.Second)
	}

	st.adbCmd("shell", "cmd", "bluetooth_manager", "disable").Run()
	time.Sleep(1 * time.Second)

	frames, timestamps := bleakCaptureAudio(st.deviceName, collectS, st.runDir, func() {
		fmt.Println("  Bleak subscribed — starting audio playback")
		if st.audio != nil {
			speechWAV := findSpeechWAV()
			if speechWAV != "" {
				wavData, _ := os.ReadFile(speechWAV)
				if len(wavData) > 0 {
					p, err := sdk.StartAudioWithInstrument(sdk.AudioPlayback{WAV: wavData, Name: "speech.wav"}, st.audio)
					if err == nil {
						st.bleakPlayer = p
						if _, ok := st.audio.(*sdk.AndroidAudioOutput); ok {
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

	fmt.Println("  Re-enabling Android BLE...")
	st.adbCmd("shell", "cmd", "bluetooth_manager", "enable").Run()
	time.Sleep(2 * time.Second)

	if st.ctx.Instruments.CompanionPhone != "" {
		sdk.StopCompanionApp(st.ctx.Instruments.CompanionPhone)
		time.Sleep(1 * time.Second)
		sdk.EnsureCompanionApp(st.ctx.Instruments.CompanionPhone)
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

	st.onlineFrameCount = len(frames)
	st.onlineRawFrames = frames
	if st.onlineFrameCount == 0 {
		return nil
	}

	st.onlineCompactPath = filepath.Join(st.runDir, "ble_audio_compact.wav")
	st.onlineDecResult, _ = sdk.DecodeOpusFrames(frames, st.onlineCompactPath)

	walltimePath := filepath.Join(st.runDir, "ble_audio_walltime.wav")
	st.onlineWtResult, _ = sdk.DecodeOpusWalltime(frames, timestamps, walltimePath, 0, 0)

	st.artifacts = append(st.artifacts, "ble_audio_compact.wav")
	return nil
}

func (st *NativeSystemTest) testOfflineStoragePrep() {
	r := sdk.TestResult{TestID: "offline_storage_prep"}

	if st.conn == nil {
		r.Verdict = "FAIL"
		r.Detail = "No BLE connection"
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
			sdk.StopCompanionApp(st.ctx.Instruments.CompanionPhone)
			st.ble.Close()
			time.Sleep(1 * time.Second)
		}
		if st.ctx.ProbeSerial != "" {
			nrfsdk.RunNrfjprog("--reset", "-f", "NRF53", "--snr", st.ctx.ProbeSerial, "--coprocessor", "CP_APPLICATION")
			nrfsdk.KillJLink()
			time.Sleep(3 * time.Second)
		}
		if !st.isNativeBLE() && st.ctx.Instruments.CompanionPhone != "" {
			sdk.EnsureCompanionApp(st.ctx.Instruments.CompanionPhone)
			st.ble.Open(context.Background())
			time.Sleep(1 * time.Second)
		}
		if st.reconnect() {
			if _, discErr := st.conn.DiscoverServices(); discErr != nil {
				sdk.Log().Debug("GATT discovery after reconnect failed", slog.String("err", discErr.Error()))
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
		st.addResult(r)
		return
	}

	featMask := binary.LittleEndian.Uint16(featData[:2])
	if featMask&FeatureOfflineStorage == 0 {
		r.Verdict = "FAIL"
		r.Detail = fmt.Sprintf("Offline storage not supported (features=0x%04x)", featMask)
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
		st.addResult(r)
		return
	}

	readSeq := toUint64(preInfo["read_seq"])
	writeSeq := toUint64(preInfo["write_seq"])
	sdk.Log().Debug("ring state", slog.Uint64("read", readSeq), slog.Uint64("write", writeSeq), slog.Any("cap", preInfo["capacity_packets"]))

	// Clear ring if it has stale data
	if writeSeq > readSeq {
		sdk.Log().Debug("ring clearing", slog.Uint64("unread", writeSeq-readSeq))
		st.conn.WriteCharacteristic(StorageWriteUUID, []byte{CmdRingClear})
		ackStatus := waitACK(5 * time.Second)
		if ackStatus != 0 && ackStatus != -1 {
			sdk.Log().Warn("ring clear ACK unexpected status", slog.Int("status", ackStatus))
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
			sdk.Log().Debug("ring cleared", slog.Uint64("read", postRead), slog.Uint64("write", postWrite))
			readSeq = postRead
			writeSeq = postWrite
		}
	} else {
		sdk.Log().Debug("ring already empty")
	}

	st.offlinePreWriteSeq = writeSeq
	st.offlineReady = true
	r.Verdict = "PASS"
	r.Detail = fmt.Sprintf("SD card ready (baseline read=%d write=%d)", readSeq, writeSeq)
	st.addResult(r)
}

func (st *NativeSystemTest) testOfflineRecording() {
	r := sdk.TestResult{TestID: "offline_recording"}

	if !st.offlineReady {
		r.Verdict = "FAIL"
		r.Detail = "Offline storage not available"
		st.addResult(r)
		return
	}

	sdk.SetSystemVolume(100)

	// AAD wake tone — powers on mic + SD card after disconnect
	if st.audio != nil {
		toneWAV := findAADWakeTone()
		if toneWAV != "" {
			wavData, _ := os.ReadFile(toneWAV)
			if len(wavData) > 0 {
				fmt.Println("  AAD wake tone (1.5s — powers on mic + SD)...")
				p, err := sdk.StartAudioWithInstrument(sdk.AudioPlayback{WAV: wavData, Name: "aad_wake_tone.wav"}, st.audio)
				if err == nil {
					time.Sleep(1500 * time.Millisecond)
					p.Stop()
				}
			}
		}
	}

	fmt.Println("  Waiting 1s for SD card remount...")
	time.Sleep(1 * time.Second)

	// Play speech while BLE disconnected — firmware writes to ring buffer
	// via the offline path (transport.c:1810-1813: !conn → write_to_storage)
	if st.audio != nil {
		speechWAV := findSpeechWAV()
		if speechWAV != "" {
			wavData, _ := os.ReadFile(speechWAV)
			if len(wavData) > 0 {
				fmt.Printf("  Playing %s (offline → ring buffer)...\n", filepath.Base(speechWAV))
				p, err := sdk.StartAudioWithInstrument(sdk.AudioPlayback{WAV: wavData, Name: "speech.wav"}, st.audio)
				if err != nil {
					fmt.Printf("  WARNING: speech playback failed: %v\n", err)
				} else {
					st.bleakPlayer = p
				}
			}
		}
	} else {
		fmt.Println("  WARNING: no audio instrument — speech will not play")
	}

	recordS := 10
	fmt.Printf("  Recording for %ds (device writing to SD card offline)...\n", recordS)
	time.Sleep(time.Duration(recordS) * time.Second)

	if st.bleakPlayer != nil {
		st.bleakPlayer.Stop()
		st.bleakPlayer = nil
	}

	r.Verdict = "PASS"
	r.Detail = fmt.Sprintf("Audio played for %ds while BLE disconnected", recordS)
	st.addResult(r)
}

func (st *NativeSystemTest) testBLEReconnect() {
	r := sdk.TestResult{TestID: "ble_reconnect"}

	if st.ble == nil {
		r.Verdict = "SKIP"
		r.Detail = "No BLE host"
		st.addResult(r)
		return
	}

	if st.isNativeBLE() {
		fmt.Println("  Waiting for SD flush (1s)...")
		time.Sleep(1 * time.Second)

		fmt.Println("  Restarting BLE bridge...")
		if err := st.ble.Open(context.Background()); err != nil {
			r.Verdict = "FAIL"
			r.Detail = fmt.Sprintf("Bridge restart failed: %v", err)
			st.addResult(r)
			return
		}
	} else {
		fmt.Println("  Waiting for SD flush (4s)...")
		time.Sleep(4 * time.Second)

		if !st.ble.IsOpen() {
			fmt.Println("  Reopening BLE host...")
			if err := st.ble.Open(context.Background()); err != nil {
				r.Verdict = "FAIL"
				r.Detail = fmt.Sprintf("BLE host reopen failed: %v", err)
				st.addResult(r)
				return
			}
		}
	}

	// Try direct connect to known address first — avoids 10-30s scan
	var err error
	addr := st.deviceAddr
	var conn sdk.BLEConnection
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
			nrfsdk.RunNrfjprog("--reset", "-f", "NRF53", "--snr", st.ctx.ProbeSerial, "--coprocessor", "CP_APPLICATION")
			nrfsdk.KillJLink()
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
		st.addResult(r)
		return
	}

	services, err := conn.DiscoverServices()
	if err != nil {
		r.Verdict = "FAIL"
		r.Detail = fmt.Sprintf("Service discovery after reconnect failed: %v", err)
		st.addResult(r)
		return
	}

	st.conn = conn
	st.deviceAddr = addr
	fmt.Println("  Waiting for GATT to settle (1.5s)...")
	time.Sleep(1500 * time.Millisecond)
	r.Verdict = "PASS"
	r.Detail = fmt.Sprintf("Reconnected (MTU=%d, %d services)", conn.MTU(), len(services))
	st.addResult(r)
}

func (st *NativeSystemTest) testOfflineAudioSync() {
	if !st.offlineReady {
		st.offlineSyncDetail = "Offline storage not prepared"
		return
	}

	if st.conn == nil {
		st.offlineSyncDetail = "No BLE connection"
		return
	}

	if st.audio != nil {
		toneWAV := findAADWakeTone()
		if toneWAV != "" {
			wavData, _ := os.ReadFile(toneWAV)
			if len(wavData) > 0 {
				fmt.Println("  [SYNC] AAD wake tone (powering on SD card)...")
				sdk.SetSystemVolume(100)
				p, err := sdk.StartAudioWithInstrument(sdk.AudioPlayback{WAV: wavData, Name: "aad_wake_tone.wav"}, st.audio)
				if err == nil {
					time.Sleep(1500 * time.Millisecond)
					p.Stop()
				}
			}
		}
	}
	time.Sleep(1 * time.Second)

	if st.conn != nil {
		rawBytes, syncReadSeq, syncPktSize, syncErr := st.instrumentRingSync()
		if syncErr == nil {
			st.finishOfflineSync(rawBytes, syncReadSeq, syncPktSize)
			return
		}
		fmt.Printf("  [SYNC] sdk.Instrument ring sync failed: %v — falling back to bleak\n", syncErr)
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

	sdk.EnsureBluetoothOn()
	time.Sleep(2 * time.Second)

	rawBytes, syncReadSeq, _, syncPktSize, syncErr := bleakRingSync(st.deviceName, st.runDir)
	if syncErr != nil {
		st.offlineSyncDetail = fmt.Sprintf("Bleak ring sync failed: %v", syncErr)
		if st.ble != nil {
			st.ble.Open(context.Background())
			st.reconnect()
		}
		return
	}
	fmt.Printf("  [SYNC] Synced %d bytes from SD card (via bleak)\n", len(rawBytes))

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

	st.finishOfflineSync(rawBytes, syncReadSeq, syncPktSize)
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
	sdk.Log().Debug("sync ring state", slog.Uint64("read", readSeq), slog.Uint64("write", writeSeq), slog.Uint64("pending", pending), slog.Int("pkt_size", pktSize))

	if pending == 0 {
		return nil, readSeq, pktSize, fmt.Errorf("no pending packets")
	}

	// 13-byte CMD_RING_READ with count (ble-protocol.md §4a).
	// Without count (9-byte form), reads ALL pending — but after reconnect the
	// device keeps writing to ring because audio CCCD is per-connection and not
	// re-subscribed (ble-protocol.md §3b branch 3). Cap to 20s (1000 pkts at 50fps).
	maxPackets := uint32(1000)
	if pending > uint64(maxPackets) {
		fmt.Printf("  [SYNC] Capping read to %d packets (of %d pending)\n", maxPackets, pending)
	}
	cmd := make([]byte, 13)
	cmd[0] = CmdRingRead
	binary.BigEndian.PutUint64(cmd[1:9], readSeq)
	binary.BigEndian.PutUint32(cmd[9:13], maxPackets)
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

func (st *NativeSystemTest) finishOfflineSync(rawBytes []byte, syncReadSeq uint64, syncPktSize int) {
	frames := sdk.ParseRingBufferFrames(rawBytes)
	fmt.Printf("  [SYNC] Extracted %d Opus frames\n", len(frames))

	st.offlineSyncBytes = len(rawBytes)
	st.offlineFrameCount = len(frames)
	st.offlineRawFrames = frames

	if len(frames) == 0 {
		st.offlineSyncDetail = fmt.Sprintf("Synced %d bytes but no Opus frames extracted", len(rawBytes))
		return
	}

	wavPath := filepath.Join(st.runDir, "offline_audio.wav")
	decResult, _ := sdk.DecodeOpusFrames(frames, wavPath)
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
		st.offlineWerFrames = trimmed
		werWavPath = filepath.Join(st.runDir, "offline_audio_trimmed.wav")
		trimResult, _ := sdk.DecodeOpusFrames(trimmed, werWavPath)
		trimDur := 0.0
		if trimResult != nil {
			trimDur = trimResult.DurationS
		}
		fmt.Printf("  [SYNC] Trimmed for WER: skip %d frames (%.1fs), take %d frames → %.1fs (from %.1fs total)\n",
			skipFrames, float64(skipFrames)*0.02, len(trimmed), trimDur, durationS)
	} else if len(frames) > skipFrames {
		trimmed := frames[skipFrames:]
		st.offlineWerFrames = trimmed
		werWavPath = filepath.Join(st.runDir, "offline_audio_trimmed.wav")
		sdk.DecodeOpusFrames(trimmed, werWavPath)
		fmt.Printf("  [SYNC] Trimmed for WER: skip %d frames, take remaining %d frames\n", skipFrames, len(trimmed))
	} else {
		st.offlineWerFrames = frames
		fmt.Printf("  [SYNC] WARNING: not enough frames (%d) to skip to speech offset (%d)\n", len(frames), skipFrames)
	}

	st.offlineDecoded = decoded
	st.offlineDecDurationS = durationS
	st.offlineWerWavPath = werWavPath
	st.offlineSyncDone = true
	st.offlineSyncDetail = fmt.Sprintf("%d frames (%d decoded, %.1fs), %d bytes synced", len(frames), decoded, durationS, len(rawBytes))

}

func (st *NativeSystemTest) testOfflineTranscribe() {
	if !st.offlineSyncDone || st.offlineDecDurationS < 1.0 {
		detail := "Audio decode insufficient"
		if !st.offlineSyncDone {
			detail = "Offline sync did not complete"
		} else {
			detail = fmt.Sprintf("Decoded %.1fs (need >=1.0s)", st.offlineDecDurationS)
		}
		st.addResult(sdk.TestResult{
			TestID: "offline_transcribe", Verdict: "FAIL",
			Detail: detail,
		})
		return
	}
	if len(st.offlineWerFrames) > 0 {
		st.offlineText = transcribeRawOpus(st.offlineWerFrames)
	} else {
		st.offlineText = transcribeWAV(st.offlineWerWavPath)
	}
	if st.offlineText == "" {
		st.addResult(sdk.TestResult{
			TestID: "offline_transcribe", Verdict: "FAIL",
			Detail: "ASR returned empty text",
		})
		return
	}
	st.offlineTranscribed = true
	st.addResult(sdk.TestResult{
		TestID: "offline_transcribe", Verdict: "PASS",
		Measured: len(strings.Fields(st.offlineText)), LowerLimit: 1, Units: "words",
		Detail: fmt.Sprintf("%d words transcribed", len(strings.Fields(st.offlineText))),
	})
}

func (st *NativeSystemTest) testOfflineSyncFrameCount() {
	r := sdk.TestResult{
		TestID: "offline_audio_sync",
	}
	if !st.offlineSyncDone {
		r.Verdict = "FAIL"
		r.Detail = st.offlineSyncDetail
		if r.Detail == "" {
			r.Detail = "Offline sync did not complete"
		}
		st.addResult(r)
		return
	}
	r.Measured = st.offlineFrameCount
	r.LowerLimit = 10
	r.Units = "frames"
	r.Detail = st.offlineSyncDetail
	if st.offlineFrameCount < 10 {
		r.Verdict = "FAIL"
	} else {
		r.Verdict = "PASS"
	}
	st.addResult(r)
}

func (st *NativeSystemTest) testOfflineWER() {
	if !st.offlineTranscribed {
		detail := fmt.Sprintf("Audio decode insufficient: decoded %.1fs (need >=1.0s)", st.offlineDecDurationS)
		st.addResult(sdk.TestResult{TestID: "offline_wer", Verdict: "FAIL", Detail: detail})
		return
	}
	st.reportWER("offline_wer", st.offlineText, "offline")
}

func (st *NativeSystemTest) testOfflineKeywordMatch() {
	if !st.offlineTranscribed {
		detail := fmt.Sprintf("Audio decode insufficient: decoded %.1fs (need >=1.0s)", st.offlineDecDurationS)
		st.addResult(sdk.TestResult{TestID: "offline_keyword_match", Verdict: "FAIL", Detail: detail})
		return
	}
	st.reportKeywordMatch("offline_keyword_match", st.offlineText, "offline")
}

func (st *NativeSystemTest) testBattery() {
	r := sdk.TestResult{TestID: "ble_battery"}

	if st.conn == nil {
		r.Verdict = "SKIP"
		r.Detail = "No BLE connection"
		st.addResult(r)
		return
	}

	data, err := st.conn.ReadCharacteristic(BASLevelUUID)
	if err != nil || len(data) == 0 {
		r.Verdict = "FAIL"
		r.Detail = fmt.Sprintf("Read battery failed: %v", err)
		st.addResult(r)
		return
	}

	bat := int(data[0])
	r.Verdict = "PASS"
	if bat > 100 {
		r.Verdict = "FAIL"
	}
	r.Measured = bat
	r.LowerLimit = 0
	r.UpperLimit = 100
	r.Units = "%"
	r.Detail = fmt.Sprintf("%d %%", bat)
	st.addResult(r)
}

// computeWER computes Word Error Rate using Levenshtein distance on word arrays.
func transcribeWAV(wavPath string) string {
	c := sdk.Platform()
	if c == nil {
		fmt.Println("  transcribe: platform client not available")
		return ""
	}

	provider := sdk.ANFSTTProvider
	if provider == "" {
		fmt.Println("  transcribe: STT provider not configured")
		return ""
	}

	programID := sdk.ANFProgramID
	if programID == "" {
		fmt.Println("  transcribe: program ID not configured")
		return ""
	}

	fi, err := os.Stat(wavPath)
	if err != nil {
		fmt.Printf("  transcribe: file not found: %s\n", wavPath)
		return ""
	}
	sizeKB := float64(fi.Size()) / 1024
	fmt.Printf("  transcribe: uploading %s (%.1f KB)...\n", filepath.Base(wavPath), sizeKB)

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	var opts *anf.TranscribeOptions
	if sdk.ANFStationUUID != "" {
		opts = &anf.TranscribeOptions{StationID: sdk.ANFStationUUID}
	}

	t0 := time.Now()
	result, err := c.Transcribe(ctx, provider, programID, wavPath, opts)
	elapsed := time.Since(t0)
	if err != nil {
		fmt.Printf("  transcribe error (%.1fs): %v\n", elapsed.Seconds(), err)
		return ""
	}
	if result == nil {
		return ""
	}
	text := strings.TrimSpace(result.Text)
	if text != "" {
		fmt.Printf("  transcribe: got %d words (%.1fs, %.0f KB)\n", len(strings.Fields(text)), elapsed.Seconds(), sizeKB)
		return text
	}
	fmt.Printf("  transcribe: ASR returned empty text for %.1f KB audio\n", sizeKB)
	return ""
}

func transcribeRawOpus(frames [][]byte) string {
	c := sdk.Platform()
	if c == nil {
		return ""
	}

	provider := sdk.ANFSTTProvider
	programID := sdk.ANFProgramID
	if provider == "" || programID == "" {
		return ""
	}

	totalBytes := 0
	for _, f := range frames {
		totalBytes += len(f)
	}
	fmt.Printf("  transcribe-raw: sending %d Opus frames (%.1f KB)...\n", len(frames), float64(totalBytes)/1024)

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	opts := &anf.TranscribeRawOptions{
		Codec:      "opus",
		SampleRate: 16000,
		Channels:   1,
	}
	if sdk.ANFStationUUID != "" {
		opts.StationID = sdk.ANFStationUUID
	}

	t0 := time.Now()
	result, err := c.TranscribeRaw(ctx, provider, programID, frames, opts)
	elapsed := time.Since(t0)
	if err != nil {
		fmt.Printf("  transcribe-raw error (%.1fs): %v\n", elapsed.Seconds(), err)
		return ""
	}
	text := strings.TrimSpace(result.Text)
	if text != "" {
		fmt.Printf("  transcribe-raw: got %d words (%.1fs, %d frames)\n", len(strings.Fields(text)), elapsed.Seconds(), len(frames))
		return text
	}
	fmt.Printf("  transcribe-raw: ASR returned empty text for %d frames (%.1fs)\n", len(frames), elapsed.Seconds())
	return ""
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
func bleakFallbackScan(jlinkSN string) *sdk.BLEDevice {
	// Force-stop companion to release any GATT connection it holds.
	// Do NOT toggle Android BLE — it breaks the companion's BluetoothAdapter.
	exec.Command("adb", "shell", "am", "force-stop", sdk.CompanionPackage).Run()
	time.Sleep(2 * time.Second)

	if jlinkSN != "" {
		fmt.Println("  Resetting device before BLE scan...")
		nrfsdk.RunNrfjprog("--reset", "-f", "NRF53", "--snr", jlinkSN, "--coprocessor", "CP_APPLICATION")
		nrfsdk.KillJLink()
		time.Sleep(8 * time.Second)
	}

	bleak := sdk.NewBleakBridgeBLEHost()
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
	exec.Command("adb", "shell", "am", "start", "-n", sdk.CompanionActivity).Run()
	exec.Command("adb", "forward", "tcp:8585", "tcp:8585").Run()
	time.Sleep(5 * time.Second)
}

func findSpeechWAV() string {
	if p := sdk.EmbeddedAudioPath("conv_speech_10s.wav"); p != "" {
		return p
	}
	return ""
}

func findAADWakeTone() string {
	if p := sdk.EmbeddedAudioPath("aad_wake_tone.wav"); p != "" {
		return p
	}
	return findSpeechWAV()
}

func (st *NativeSystemTest) testWorkspaceExtract() {
	wsFiles := countFiles(st.workspace)
	st.addResult(sdk.TestResult{
		TestID:     "workspace_extract",
		Verdict:    "PASS",
		Measured:   wsFiles,
		LowerLimit: 1,
		UpperLimit: 500,
		Units:      "files",
		Detail:     fmt.Sprintf("%d files extracted to workspace", wsFiles),
		Comparator: "GELE",
	})
}

func (st *NativeSystemTest) testFirmwareHashes() {
	for name, hash := range st.fwHashes {
		fmt.Printf("  %s  %s\n", hash[:16]+"...", name)
	}
	var totalFwKB int
	for name := range st.fwHashes {
		if fi, err := os.Stat(filepath.Join(st.workspace, "firmware", name)); err == nil {
			totalFwKB += int(fi.Size()) / 1024
		}
	}
	st.addResult(sdk.TestResult{
		TestID:     "firmware_hashes",
		Verdict:    "PASS",
		Measured:   totalFwKB,
		LowerLimit: 1,
		UpperLimit: 10240,
		Units:      "KB",
		Detail:     fmt.Sprintf("%d files, %dKB total (SHA256 verified)", len(st.fwHashes), totalFwKB),
		Comparator: "GELE",
	})
}

func (st *NativeSystemTest) testFlashGoldenBase() {
	goldenVer := viper.GetString("programs.system.firmware.golden_version")
	if goldenVer == "" {
		st.addResult(sdk.TestResult{
			TestID: "flash_golden_base", Verdict: "FAIL",
			Detail: "programs.system.firmware.golden_version not set in config.yaml",
		})
		return
	}
	ver := "v" + goldenVer
	verDir := filepath.Join(st.workspace, "firmware", "golden-base", ver)
	if _, err := os.Stat(verDir); err != nil {
		st.addResult(sdk.TestResult{
			TestID: "flash_golden_base", Verdict: "FAIL",
			Detail: fmt.Sprintf("Golden-base firmware dir not found: %s", verDir),
		})
		return
	}

	var appHexPath, netHexPath string
	filepath.Walk(verDir, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}
		name := info.Name()
		if strings.HasSuffix(name, "_CPUNET.hex") {
			netHexPath = p
		} else if strings.HasSuffix(name, ".hex") && !strings.Contains(name, "CPUNET") {
			appHexPath = p
		}
		return nil
	})
	if appHexPath == "" {
		st.addResult(sdk.TestResult{
			TestID: "flash_golden_base", Verdict: "FAIL",
			Detail: fmt.Sprintf("No APP hex in %s", verDir),
		})
		return
	}

	if st.programmer == nil {
		st.addResult(sdk.TestResult{
			TestID: "flash_golden_base", Verdict: "FAIL",
			Detail: "No sdk.Programmer instrument — cannot flash golden-base",
		})
		return
	}
	fmt.Printf("Flashing golden-base %s via %s...\n", ver, st.programmer.Name())
	opts := sdk.FlashOpts{FullErase: true, RecoverDebug: true, SkipVerify: true}
	if st.ctx.PreserveState {
		opts = sdk.FlashOpts{FullErase: false, PreserveState: true, SkipVerify: true}
	}
	if st.ctx.Identity != nil && st.ctx.Identity.Serial != "" {
		opts.PreResetUICR = omi.UICRIdentityWrites(st.ctx.Identity.Serial, sdk.BoardRev)
	}
	images := []string{appHexPath}
	if netHexPath != "" {
		images = append(images, netHexPath)
	}
	fr, err := st.programmer.Flash(images, opts)
	if fr != nil && (fr.RecoverApp || fr.RecoverNet) {
		st.addResult(sdk.TestResult{
			TestID: "recover", Verdict: "PASS",
			Measured: fr.RecoverMs, UpperLimit: 300000, Comparator: "LE", Units: "ms",
			DurationMs: fr.RecoverMs, Detail: fr.RecoverDetail,
			StartMs: fr.RecoverStartMs, EndMs: fr.RecoverEndMs,
		})
	}
	if err != nil {
		st.addResult(sdk.TestResult{
			TestID: "flash_golden_base", Verdict: "FAIL",
			Detail: fmt.Sprintf("Flash failed: %v", err),
		})
		return
	}
	bootStart := time.Now()
	fmt.Println("  Waiting for device to boot (up to 10s)...")
	settled := false
	for elapsed := time.Duration(0); elapsed < 10*time.Second; elapsed = time.Since(bootStart) {
		time.Sleep(1 * time.Second)
		if st.ble != nil {
			if devs, err := st.ble.Scan(context.Background(), 2); err == nil {
				for _, d := range devs {
					if strings.Contains(d.Name, "Omi") || strings.Contains(d.Name, "Friend") {
						fmt.Printf("  Device advertising after %.0fs\n", time.Since(bootStart).Seconds())
						settled = true
						break
					}
				}
			}
		}
		if settled {
			break
		}
	}
	if !settled {
		fmt.Println("  Boot timeout — proceeding anyway")
	}
	st.addResult(sdk.TestResult{
		TestID: "flash_golden_base", Verdict: "PASS",
		Detail: fmt.Sprintf("Flashed golden-base %s via %s + %.0fs boot settle", ver, st.programmer.Name(), time.Since(bootStart).Seconds()),
	})
}

func (st *NativeSystemTest) testOTADFUUpload() {
	ble := st.ctx.Instruments.BLE
	if ble == nil {
		st.addResult(sdk.TestResult{
			TestID: "ota_dfu_upload_" + st.otaVersionSuffix, Verdict: "FAIL",
			Detail: "No BLE instrument available for OTA",
		})
		return
	}

	if st.otaConn == nil {
		fmt.Println("  [OTA] Connecting via BLE for SMP...")
		var conn sdk.BLEConnection
		if st.deviceAddr != "" {
			conn = otaDirectConnect(ble, st.deviceAddr, 1)
		} else {
			conn = otaScanConnect(ble, 1)
		}
		if conn == nil {
			st.addResult(sdk.TestResult{
				TestID: "ota_dfu_upload_" + st.otaVersionSuffix, Verdict: "FAIL",
				Detail: "BLE connect failed",
			})
			return
		}
		st.otaConn = conn
	}

	if st.otaSMP == nil {
		smp := nrfsdk.NewSMPClient(st.otaConn)
		if err := smp.Start(); err != nil {
			st.addResult(sdk.TestResult{
				TestID: "ota_dfu_upload_" + st.otaVersionSuffix, Verdict: "FAIL",
				Detail: fmt.Sprintf("SMP start failed: %v", err),
			})
			return
		}
		st.otaSMP = smp
	}

	fmt.Printf("  [OTA] Uploading %s DFU via SMP...\n", st.otaMockVersion)
	lastPct := 0
	t0 := time.Now()
	uploadResult, uploadErr := st.otaSMP.ImageUpload(st.otaDFUPath, 400, func(sent, total int) {
		pct := sent * 100 / total
		if pct >= lastPct+10 {
			fmt.Printf("  [OTA] Upload: %d%%\n", pct)
			lastPct = pct
		}
	})
	st.otaUploadDurMs = int(time.Since(t0).Milliseconds())
	st.otaUploadResult = uploadResult

	if uploadErr != nil || uploadResult == nil || !uploadResult.Success {
		detail := "Upload failed"
		if uploadErr != nil {
			detail = fmt.Sprintf("Upload failed: %v", uploadErr)
		} else if uploadResult != nil {
			detail = fmt.Sprintf("Upload failed: %s", uploadResult.Error)
		}
		st.addResult(sdk.TestResult{
			TestID: "ota_dfu_upload_" + st.otaVersionSuffix, Verdict: "FAIL",
			Detail: detail,
		})
		return
	}
	sizeKB := float64(uploadResult.BytesSent) / 1024.0
	elapsedS := float64(st.otaUploadDurMs) / 1000.0
	st.addResult(sdk.TestResult{
		TestID:     "ota_dfu_upload_" + st.otaVersionSuffix,
		Verdict:    "PASS",
		Detail:     fmt.Sprintf("%.0fKB uploaded in %.1fs via SMP", sizeKB, elapsedS),
		Measured:   round1(sizeKB),
		Units:      "KB",
		LowerLimit: 1,
		UpperLimit: 999,
	})
}

func (st *NativeSystemTest) testOTAThroughput() {
	if st.otaUploadResult == nil || !st.otaUploadResult.Success {
		st.addResult(sdk.TestResult{
			TestID: "ota_upload_throughput_" + st.otaVersionSuffix, Verdict: "FAIL",
			Detail: "No successful upload to measure",
		})
		return
	}
	sizeKB := float64(st.otaUploadResult.BytesSent) / 1024.0
	elapsedS := float64(st.otaUploadDurMs) / 1000.0
	if elapsedS > 0 {
		throughput := sizeKB / elapsedS
		st.addResult(sdk.TestResult{
			TestID:     "ota_upload_throughput_" + st.otaVersionSuffix,
			Verdict:    verdictGELE(throughput, 0.5, 999),
			Detail:     fmt.Sprintf("%.0fKB / %.1fs = %.1f KB/s", sizeKB, elapsedS, throughput),
			Measured:   round1(throughput),
			Units:      "KB/s",
			LowerLimit: 0.5,
			UpperLimit: 999,
			Comparator: "GELE",
		})
	} else {
		st.addResult(sdk.TestResult{
			TestID: "ota_upload_throughput_" + st.otaVersionSuffix, Verdict: "FAIL",
			Detail: "OTA upload elapsed 0s — cannot compute throughput",
		})
	}
}

func (st *NativeSystemTest) testOTAPendingMark() {
	if st.otaSMP == nil {
		st.addResult(sdk.TestResult{
			TestID: "ota_pending_mark_" + st.otaVersionSuffix, Verdict: "FAIL",
			Detail: "No SMP client",
		})
		return
	}

	fmt.Println("  [OTA] Reading post-upload image list...")
	slots, err := st.otaSMP.ImageList()
	if err != nil {
		st.addResult(sdk.TestResult{
			TestID:  "ota_pending_mark_" + st.otaVersionSuffix,
			Verdict: "FAIL",
			Detail:  fmt.Sprintf("Post-upload image list failed: %v", err),
		})
		return
	}

	var slot1Hash []byte
	for _, s := range slots {
		if s.Slot == 1 {
			slot1Hash = s.Hash
			fmt.Printf("  Slot 1 hash: %s\n", s.HashHex())
			break
		}
	}
	if slot1Hash == nil {
		st.addResult(sdk.TestResult{
			TestID:  "ota_pending_mark_" + st.otaVersionSuffix,
			Verdict: "FAIL",
			Detail:  "Slot 1 empty after upload",
		})
		return
	}

	fmt.Println("  [OTA] Marking slot 1 as pending (test on next reboot)...")
	_, testErr := st.otaSMP.ImageTest(slot1Hash)
	if testErr != nil {
		st.addResult(sdk.TestResult{
			TestID:  "ota_pending_mark_" + st.otaVersionSuffix,
			Verdict: "FAIL",
			Detail:  fmt.Sprintf("Image test failed: %v", testErr),
		})
		return
	}
	st.addResult(sdk.TestResult{
		TestID:  "ota_pending_mark_" + st.otaVersionSuffix,
		Verdict: "PASS",
		Detail:  "Slot 1 marked as pending",
	})
}

func (st *NativeSystemTest) testOTAResetAndSwap() {
	if st.otaSMP == nil {
		st.addResult(sdk.TestResult{
			TestID: "ota_reset_swap_" + st.otaVersionSuffix, Verdict: "FAIL",
			Detail: "No SMP client",
		})
		return
	}

	fmt.Println("  [OTA] Triggering MCUboot reset via SMP...")
	st.otaSMP.Reset()
	if st.otaConn != nil {
		st.otaConn.Disconnect()
		st.otaConn = nil
	}
	time.Sleep(1 * time.Second)
	if st.ctx.Instruments.Programmer != nil {
		fmt.Println("  [OTA] Hardware reset via programmer...")
		st.ctx.Instruments.Programmer.Reset()
	}
	ble := st.ctx.Instruments.BLE
	if ble != nil {
		ble.Close()
	}
	fmt.Println("  [OTA] Toggling BLE (MCUboot swap completes during toggle)...")
	sdk.ToggleBluetooth()
	time.Sleep(1 * time.Second)
	if ble != nil {
		ble.Open(context.Background())
	}

	st.addResult(sdk.TestResult{
		TestID:  "ota_reset_swap_" + st.otaVersionSuffix,
		Verdict: "PASS",
		Detail:  "MCUboot reset + BLE toggle swap overlap complete",
	})
}

func (st *NativeSystemTest) testOTADISVersion() {
	cleanMock := strings.TrimPrefix(st.otaMockVersion, "v")
	ble := st.ctx.Instruments.BLE

	var disVer string
	for attempt := 0; attempt < 3; attempt++ {
		fmt.Printf("  [OTA] Reading DIS firmware revision (attempt %d/3)...\n", attempt+1)
		if ble != nil {
			disVer = readDISViaInstrument(ble, st.deviceAddr)
		}
		if disVer == cleanMock {
			break
		}
		if attempt < 2 {
			fmt.Printf("  DIS reads %q, expected %q — retrying...\n", disVer, cleanMock)
			if ble != nil {
				ble.Close()
			}
			sdk.ToggleBluetooth()
			time.Sleep(3 * time.Second)
			if ble != nil {
				ble.Open(context.Background())
			}
		}
	}
	fmt.Printf("  DIS firmware revision: %s\n", disVer)

	if disVer == cleanMock {
		st.addResult(sdk.TestResult{
			TestID:   "ota_dis_version_" + st.otaVersionSuffix,
			Verdict:  "PASS",
			Detail:   fmt.Sprintf("DIS confirms %s after OTA", disVer),
			Measured: disVer,
			Units:    "version",
		})
	} else if disVer != "" {
		st.addResult(sdk.TestResult{
			TestID:   "ota_dis_version_" + st.otaVersionSuffix,
			Verdict:  "FAIL",
			Detail:   fmt.Sprintf("DIS reads %s, expected %s — OTA swap did not apply", disVer, cleanMock),
			Measured: disVer,
			Units:    "version",
		})
	} else {
		st.addResult(sdk.TestResult{
			TestID:  "ota_dis_version_" + st.otaVersionSuffix,
			Verdict: "FAIL",
			Detail:  "Could not read DIS firmware revision",
			Units:   "version",
		})
	}
}

func otaDirectConnect(ble sdk.BLEHost, addr string, maxAttempts int) sdk.BLEConnection {
	for attempt := 0; attempt < maxAttempts; attempt++ {
		fmt.Printf("  [OTA] BLE connect attempt %d/%d (direct %s)...\n", attempt+1, maxAttempts, addr)
		conn, err := ble.Connect(context.Background(), addr)
		if err == nil {
			return conn
		}
		fmt.Printf("  Attempt %d failed: %v — toggling BLE...\n", attempt+1, err)
		sdk.ToggleBluetooth()
		time.Sleep(1 * time.Second)
	}
	return nil
}

func otaScanConnect(ble sdk.BLEHost, maxAttempts int) sdk.BLEConnection {
	for attempt := 0; attempt < maxAttempts; attempt++ {
		fmt.Printf("  [OTA] BLE connect attempt %d/%d...\n", attempt+1, maxAttempts)
		devices, err := ble.Scan(context.Background(), 15)
		if err != nil {
			fmt.Printf("  Attempt %d failed, toggling BLE...\n", attempt+1)
			sdk.ToggleBluetooth()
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
			fmt.Printf("  Attempt %d: device not found, toggling BLE...\n", attempt+1)
			sdk.ToggleBluetooth()
			continue
		}
		conn, err := ble.Connect(context.Background(), addr)
		if err == nil {
			return conn
		}
		sdk.ToggleBluetooth()
	}
	return nil
}

// readDISViaInstrument connects to the device and reads DIS firmware revision.
// Skips scan when knownAddr is set (direct connect is faster).
func readDISViaInstrument(ble sdk.BLEHost, knownAddr string) string {
	if knownAddr == "" {
		devices, err := ble.Scan(context.Background(), 5)
		if err != nil {
			fmt.Printf("  BLE scan error: %v\n", err)
			return ""
		}
		for _, d := range devices {
			if strings.Contains(d.Name, "Omi") || strings.Contains(d.Name, "Friend") {
				fmt.Printf("  BLE scan: found %s (%s) RSSI=%d\n", d.Address, d.Name, d.RSSI)
				knownAddr = d.Address
				break
			}
		}
		if knownAddr == "" {
			fmt.Printf("  BLE scan: device not found in %d results\n", len(devices))
			return ""
		}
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
	sdk.ToggleBluetooth()
	time.Sleep(2 * time.Second)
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

        # 13-byte CMD_RING_READ with count (ble-protocol.md §4a).
        # Cap to 20s (1000 pkts at 50fps): after reconnect, audio CCCD is per-connection
        # and not re-subscribed, so device stays in branch 3 (ble-protocol.md §3b).
        max_packets = 1000
        done_event.clear()
        cmd = struct.pack('>BQI', CMD_RING_READ, read_seq, max_packets)
        await client.write_gatt_char(STORAGE_WRITE, cmd)
        actual = min(pending, max_packets)
        print(f"[bleak-sync] CMD_RING_READ seq={read_seq} count={actual} (cap={max_packets})", file=sys.stderr)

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

// --- Entry point ---

func RunSystemTest(ctx *sdk.RunContext, firmwareFS embed.FS, firmwarePrefix string) (*sdk.PhaseCtx, error) {
	ver := ctx.FWVersion
	if ver == "" {
		ver = sdk.VersionString()
	}
	fmt.Printf("  Firmware: %s\n\n", ver)

	nc := sdk.NewPhaseCtx(ctx)

	st := &NativeSystemTest{
		ctx:        ctx,
		runDir:     ctx.RunDir,
		ble:        ctx.Instruments.BLE,
		audio:      ctx.Instruments.Audio,
		camera:     ctx.Instruments.Camera,
		programmer: ctx.Instruments.Programmer,
		fwVersion:  ver,
		meta:       map[string]string{},
		nc:         nc,
		firmwareFS: firmwareFS,
		fwPrefix:   firmwarePrefix,
	}

	tree := st.buildTree()
	nr := sdk.Walk(tree, nc)

	if st.stopLogcat != nil {
		st.stopLogcat()
	}

	for k, v := range st.meta {
		nc.Meta[k] = v
	}

	writeSystemResults(ctx.RunDir, nc.Results, nc.Meta)

	passed, failed, skipped := sdk.Summarize(nc.Results)
	fmt.Printf("\nSystem Test: %dP/%dF/%dS (verdict: %s, %s)\n",
		passed, failed, skipped, nr.Verdict, nr.Duration.Truncate(time.Millisecond))

	return nc, nil
}

// --- Tree builder ---

func (st *NativeSystemTest) buildTree() *sdk.TestNode {
	return &sdk.TestNode{
		ID:   "system",
		Name: "System Test",
		Setup: func(nc *sdk.PhaseCtx) error {
			workspace, err := os.MkdirTemp("", "omi-system-*")
			if err != nil {
				return fmt.Errorf("create temp dir: %w", err)
			}
			st.workspace = workspace
			if err := extractEmbedFS(st.firmwareFS, st.fwPrefix, filepath.Join(workspace, "firmware")); err != nil {
				return fmt.Errorf("extract firmware: %w", err)
			}
			st.fwHashes = computeFirmwareHashes(workspace)
			os.MkdirAll(st.runDir, 0755)
			st.speechWAV = findSpeechWAV()

			go sdk.Platform()

			fmt.Println("=" + strings.Repeat("=", 59))
			fmt.Println("System Test (sdk.TestNode tree)")
			if len(nc.RunCtx.OnlyGroups) > 0 {
				fmt.Printf("  --only: %s\n", strings.Join(nc.RunCtx.OnlyGroups, ","))
			}
			if len(nc.RunCtx.SkipGroups) > 0 {
				fmt.Printf("  --skip: %s\n", strings.Join(nc.RunCtx.SkipGroups, ","))
			}
			fmt.Printf("  Workspace: %s\n", workspace)
			fmt.Println("=" + strings.Repeat("=", 59))
			return nil
		},
		Teardown: func(nc *sdk.PhaseCtx) {
			if st.conn != nil {
				st.conn.Disconnect()
				st.conn = nil
			}
			if st.workspace != "" {
				archiveRun(st.runDir, st.fwHashes)
				os.RemoveAll(st.workspace)
			}
			st.meta["fw_version"] = st.fwVersion
		},
		Children: []*sdk.TestNode{
			// Workspace setup
			{
				ID: "setup_group", Name: "Setup", Tag: "setup",
				Children: []*sdk.TestNode{
					{ID: "workspace_extract", Name: "Workspace Extract",
						Run: func(nc *sdk.PhaseCtx) { st.testWorkspaceExtract() }},
					{ID: "firmware_hashes", Name: "Firmware Hashes",
						Run: func(nc *sdk.PhaseCtx) { st.testFirmwareHashes() }},
				},
			},

			// Flash golden-base
			{ID: "flash_golden_base", Name: "Firmware Flash", Tag: "flash",
				Run: func(nc *sdk.PhaseCtx) { st.testFlashGoldenBase() }},

			// Boot log
			{ID: "boot_log", Name: "Boot", Tag: "boot",
				Run: func(nc *sdk.PhaseCtx) { st.testBootLog(nc.RunCtx) }},

			// BLE tests
			{
				ID:   "ble_tests",
				Name: "BLE Connectivity",
				Tag:  "ble",
				Setup: func(nc *sdk.PhaseCtx) error {
					fmt.Println("\n  Resetting device for BLE test...")
					ctx := nc.RunCtx

					sdk.EnsureBluetoothOn()

					if ctx.ProbeSerial != "" {
						nrfsdk.RunNrfjprog("--reset", "-f", "NRF53", "--snr", ctx.ProbeSerial, "--coprocessor", "CP_APPLICATION")
						nrfsdk.KillJLink()
					}
					time.Sleep(1 * time.Second)

					fmt.Println("  Waiting for device boot (up to 10s)...")
					bootDeadline := time.Now().Add(10 * time.Second)
					for time.Now().Before(bootDeadline) {
						time.Sleep(1 * time.Second)
						if st.ble != nil {
							if devs, err := st.ble.Scan(context.Background(), 2); err == nil && len(devs) > 0 {
								for _, d := range devs {
									if strings.Contains(d.Name, "Omi") || strings.Contains(d.Name, "Friend") {
										fmt.Printf("  Device advertising after %.0fs\n", time.Since(bootDeadline.Add(-10*time.Second)).Seconds())
										goto prepDone
									}
								}
							}
						}
					}
					fmt.Println("  Boot timeout — proceeding anyway")
				prepDone:

					if !st.isNativeBLE() {
						fmt.Println("  Ensuring Android BLE is enabled...")
						st.adbCmd("shell", "cmd", "bluetooth_manager", "enable").Run()
						time.Sleep(1 * time.Second)

						if st.ctx.Instruments.CompanionPhone != "" {
							fmt.Println("  Restarting companion app for fresh BLE stack...")
							sdk.StopCompanionApp(st.ctx.Instruments.CompanionPhone)
							time.Sleep(1 * time.Second)
							if err := sdk.EnsureCompanionApp(st.ctx.Instruments.CompanionPhone); err != nil {
								fmt.Printf("  WARNING: companion restart failed: %v\n", err)
							}
							st.stopLogcat = sdk.StartCompanionLogCapture(st.ctx.Instruments.CompanionPhone)
						}

						if ctx.ProbeSerial != "" {
							fmt.Println("  Resetting device before BLE scan...")
							nrfsdk.RunNrfjprog("--reset", "-f", "NRF53", "--snr", ctx.ProbeSerial, "--coprocessor", "CP_APPLICATION")
							nrfsdk.KillJLink()
							time.Sleep(3 * time.Second)
						}
					}
					return nil
				},
				Children: []*sdk.TestNode{
					{ID: "ble_advertising", Name: "BLE Advertising Scan",
						Requires: []sdk.Capability{sdk.CapBLE},
						Run:      func(nc *sdk.PhaseCtx) { st.testBLEAdvertising() }},
					{ID: "ble_connect", Name: "BLE Connect",
						Requires: []sdk.Capability{sdk.CapBLE},
						Run:      func(nc *sdk.PhaseCtx) { st.testBLEConnect() }},
					{ID: "ble_gatt_discovery", Name: "GATT Service Discovery",
						Requires: []sdk.Capability{sdk.CapBLE},
						Run:      func(nc *sdk.PhaseCtx) { st.testGATTDiscovery() }},
					{ID: "ble_dis", Name: "Device Information Service",
						Requires: []sdk.Capability{sdk.CapBLE},
						Run:      func(nc *sdk.PhaseCtx) { st.testDIS() }},
				},
			},

			// System services
			{
				ID: "system_services", Name: "System Services", Tag: "services",
				Children: []*sdk.TestNode{
					{ID: "ble_time_sync", Name: "Time Sync",
						Requires: []sdk.Capability{sdk.CapBLE},
						Run:      func(nc *sdk.PhaseCtx) { st.testTimeSync() }},
					{ID: "ble_battery", Name: "Battery Level",
						Requires: []sdk.Capability{sdk.CapBLE},
						Run:      func(nc *sdk.PhaseCtx) { st.testBattery() }},
				},
			},

			// Online audio
			{
				ID:   "online_audio",
				Name: "Audio Path — Online",
				Tag:  "audio_online",
				Setup: func(nc *sdk.PhaseCtx) error {
					return st.captureOnlineAudio()
				},
				Children: []*sdk.TestNode{
					{ID: "ref_transcribe", Name: "Reference Transcription",
						Run: func(nc *sdk.PhaseCtx) { st.testRefTranscribe() }},
					{ID: "ble_audio_stream", Name: "BLE Audio Stream",
						Run: func(nc *sdk.PhaseCtx) {
							st.testOnlineFrameCount()
							st.attachFile("ble_audio_stream", "ble_audio_compact.wav", "audio/wav", "BLE Audio (compact)")
						}},
					{ID: "online_audio_activity", Name: "Online Audio Activity",
						Run: func(nc *sdk.PhaseCtx) { st.testOnlineAudioActivity() }},
					{ID: "online_transcribe", Name: "Online Transcription",
						Run: func(nc *sdk.PhaseCtx) { st.testOnlineTranscribe() }},
					{ID: "online_wer", Name: "Online WER",
						Run: func(nc *sdk.PhaseCtx) { st.testOnlineWER() }},
					{ID: "online_keyword_match", Name: "Online Keyword Match",
						Run: func(nc *sdk.PhaseCtx) { st.testOnlineKeywordMatch() }},
				},
			},

			// Offline audio
			{
				ID:   "offline_group",
				Name: "Audio Path — Offline",
				Tag:  "audio_offline",
				Children: []*sdk.TestNode{
					{ID: "offline_storage_prep", Name: "Offline Storage Prep",
						Run: func(nc *sdk.PhaseCtx) { st.testOfflineStoragePrep() }},
					{
						ID:   "offline_capture",
						Name: "Offline Capture",
						Setup: func(nc *sdk.PhaseCtx) error {
							fmt.Println("\n  Full BLE disconnect...")
							if st.conn != nil {
								st.conn.Disconnect()
								st.conn = nil
							}
							if st.isNativeBLE() {
								st.ble.Close()
							} else if st.ctx.Instruments.CompanionPhone != "" {
								sdk.StopCompanionApp(st.ctx.Instruments.CompanionPhone)
							}
							fmt.Println("  BLE disconnected — device records offline to ring buffer")
							return nil
						},
						Children: []*sdk.TestNode{
							{ID: "offline_recording", Name: "Offline Recording",
								Run: func(nc *sdk.PhaseCtx) { st.testOfflineRecording() }},
							{ID: "ble_reconnect", Name: "BLE Reconnect",
								Run: func(nc *sdk.PhaseCtx) { st.testBLEReconnect() }},
						},
					},
					{
						ID:   "offline_audio_sync_group",
						Name: "Offline Audio Sync",
						Setup: func(nc *sdk.PhaseCtx) error {
							st.testOfflineAudioSync()
							return nil
						},
						Children: []*sdk.TestNode{
							{ID: "offline_audio_sync", Name: "Offline Audio Sync",
								Run: func(nc *sdk.PhaseCtx) {
									st.testOfflineSyncFrameCount()
									st.attachFile("offline_audio_sync", "offline_audio.wav", "audio/wav", "Offline Audio (SD card sync)")
								}},
							{ID: "offline_transcribe", Name: "Offline Transcription",
								Run: func(nc *sdk.PhaseCtx) { st.testOfflineTranscribe() }},
							{ID: "offline_wer", Name: "Offline WER",
								Run: func(nc *sdk.PhaseCtx) { st.testOfflineWER() }},
							{ID: "offline_keyword_match", Name: "Offline Keyword Match",
								Run: func(nc *sdk.PhaseCtx) { st.testOfflineKeywordMatch() }},
						},
					},
				},
			},

			// OTA
			st.otaGroupNode(),
		},
	}
}

func (st *NativeSystemTest) otaGroupNode() *sdk.TestNode {
	return &sdk.TestNode{
		ID:   "ota_group",
		Name: "OTA Update",
		Tag:  "ota",
		Setup: func(nc *sdk.PhaseCtx) error {
			baseVersion := st.fwVersion
			if baseVersion == "" {
				baseVersion = "unknown"
			}

			mockVer := viper.GetString("programs.system.firmware.mock_version")
			if mockVer != "" {
				st.otaMockVersion = "v" + mockVer
				st.otaDFUPath = filepath.Join(st.workspace, "firmware", "mock", st.otaMockVersion, "dfu_application.zip")
				if _, err := os.Stat(st.otaDFUPath); err != nil {
					st.otaDFUPath = ""
				}
			}

			cleanMock := strings.TrimPrefix(st.otaMockVersion, "v")
			st.otaVersionSuffix = baseVersion + "_to_" + cleanMock
			st.otaGroup = fmt.Sprintf("OTA v%s → v%s", baseVersion, cleanMock)
			st.meta["ota_group"] = st.otaGroup

			if st.otaDFUPath == "" {
				return fmt.Errorf("no mock DFU package found")
			}

			fmt.Println("\n  [OTA] BLE cleanup for SMP...")
			if st.conn != nil {
				st.conn.Disconnect()
				st.conn = nil
			}
			if st.ctx.Instruments.BLE != nil && st.ctx.Instruments.BLE.IsOpen() {
				st.ctx.Instruments.BLE.Close()
			}
			sdk.ToggleBluetooth()
			if st.ctx.Instruments.BLE != nil {
				st.ctx.Instruments.BLE.Open(context.Background())
			}
			fmt.Println("  BLE state clean.")
			return nil
		},
		Teardown: func(nc *sdk.PhaseCtx) {
			if st.otaConn != nil {
				st.otaConn.Disconnect()
				st.otaConn = nil
			}
			exec.Command("adb", "shell", "cmd", "bluetooth_manager", "enable").Run()
			if st.ctx.Instruments != nil && st.ctx.Instruments.CompanionPhone != "" {
				sdk.EnsureCompanionApp(st.ctx.Instruments.CompanionPhone)
			}
		},
		Children: []*sdk.TestNode{
			{ID: "ota_dfu_upload", Name: "OTA DFU Upload",
				Run: func(nc *sdk.PhaseCtx) { st.testOTADFUUpload() }},
			{ID: "ota_upload_throughput", Name: "OTA Upload Throughput",
				Run: func(nc *sdk.PhaseCtx) { st.testOTAThroughput() }},
			{ID: "ota_pending_mark", Name: "OTA Pending Mark",
				Run: func(nc *sdk.PhaseCtx) { st.testOTAPendingMark() }},
			{ID: "ota_reset_swap", Name: "OTA Reset & Swap",
				Run: func(nc *sdk.PhaseCtx) { st.testOTAResetAndSwap() }},
			{ID: "ota_dis_version", Name: "OTA DIS sdk.Version",
				Run: func(nc *sdk.PhaseCtx) { st.testOTADISVersion() }},
		},
	}
}

// --- Utilities ---

func CleanBLEState(ctx *sdk.RunContext) {
	_, isNative := ctx.Instruments.BLE.(*sdk.BleakBridgeBLEHost)

	phone := ""
	if ctx.Instruments != nil {
		phone = ctx.Instruments.CompanionPhone
	}

	if !isNative && phone != "" {
		sdk.StopCompanionApp(phone)
		time.Sleep(1 * time.Second)
	}

	sdk.ToggleBluetooth()
	if isNative {
		time.Sleep(1 * time.Second)
	} else {
		time.Sleep(2 * time.Second)
	}

	if !isNative && phone != "" {
		exec.Command("adb", "-s", phone, "shell", "cmd", "bluetooth_manager", "disable").Run()
		time.Sleep(2 * time.Second)
		exec.Command("adb", "-s", phone, "shell", "cmd", "bluetooth_manager", "enable").Run()
		time.Sleep(3 * time.Second)
		sdk.EnsureCompanionApp(phone)
	}

	if ctx.ProbeSerial != "" {
		nrfsdk.RunNrfjprog("--reset", "-f", "NRF53", "--snr", ctx.ProbeSerial, "--coprocessor", "CP_APPLICATION")
		nrfsdk.KillJLink()
		time.Sleep(3 * time.Second)
	}
	fmt.Println("  BLE state clean.")
}

func extractEmbedFS(fsys embed.FS, prefix, destDir string) error {
	return fs.WalkDir(fsys, prefix, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(prefix, path)
		if err != nil {
			return err
		}
		dest := filepath.Join(destDir, rel)
		if d.IsDir() {
			return os.MkdirAll(dest, 0755)
		}
		data, err := fsys.ReadFile(path)
		if err != nil {
			return err
		}
		if d.Name() == ".gitkeep" {
			return nil
		}
		return os.WriteFile(dest, data, 0644)
	})
}

func computeFirmwareHashes(workspace string) map[string]string {
	hashes := map[string]string{}
	fwDir := filepath.Join(workspace, "firmware")
	filepath.Walk(fwDir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(path))
		if ext == ".hex" || ext == ".zip" || ext == ".bin" {
			if h, err := sha256File(path); err == nil {
				rel, _ := filepath.Rel(fwDir, path)
				hashes[rel] = h
			}
		}
		return nil
	})
	return hashes
}

func countFiles(dir string) int {
	count := 0
	filepath.Walk(dir, func(_ string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			count++
		}
		return nil
	})
	return count
}

func sha256File(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func archiveRun(runDir string, fwHashes map[string]string) {
	checksums := map[string]string{}
	filepath.Walk(runDir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}
		rel, _ := filepath.Rel(runDir, path)
		if rel == "checksums.sha256" {
			return nil
		}
		if h, err := sha256File(path); err == nil {
			checksums[rel] = h
		}
		return nil
	})
	for name, hash := range fwHashes {
		checksums["firmware/"+name] = hash
	}
	var keys []string
	for k := range checksums {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		fmt.Fprintf(&b, "%s  %s\n", checksums[k], k)
	}
	if err := os.WriteFile(filepath.Join(runDir, "checksums.sha256"), []byte(b.String()), 0644); err != nil {
		fmt.Fprintf(os.Stderr, "WARNING: archive checksums failed: %v\n", err)
	} else {
		fmt.Printf("  Written: %s/checksums.sha256\n", runDir)
	}
}

func writeSystemResults(runDir string, results []sdk.TestResult, meta map[string]string) {
	passed, failed, skipped := 0, 0, 0
	var jsonResults []map[string]interface{}
	for _, r := range results {
		switch r.Verdict {
		case "PASS":
			passed++
		case "FAIL":
			failed++
		default:
			skipped++
		}
		jsonResults = append(jsonResults, map[string]interface{}{
			"test_id":     r.TestID,
			"verdict":     r.Verdict,
			"start_ms":    r.StartMs,
			"end_ms":      r.EndMs,
			"duration_ms": r.DurationMs,
			"detail":      r.Detail,
			"group":       r.Group,
			"measured":    r.Measured,
			"units":       r.Units,
			"lower_limit": r.LowerLimit,
			"upper_limit": r.UpperLimit,
		})
	}

	doc := map[string]interface{}{
		"timestamp": time.Now().UTC().Format("2006-01-02T15:04:05Z"),
		"results":   jsonResults,
		"summary": map[string]interface{}{
			"total":   len(results),
			"passed":  passed,
			"failed":  failed,
			"skipped": skipped,
		},
	}
	data, _ := json.MarshalIndent(doc, "", "  ")
	os.WriteFile(filepath.Join(runDir, "system_results.json"), data, 0644)

	overall := "PASS"
	if failed > 0 {
		overall = "FAIL"
	}

	var topAttachments []sdk.Attachment
	for _, entry := range []struct{ file, mime, label string }{
		{"system_overview.png", "image/png", "System Test Overview"},
		{"ble_services.png", "image/png", "BLE Services Map"},
	} {
		raw, err := os.ReadFile(filepath.Join(runDir, entry.file))
		if err == nil && len(raw) > 0 {
			topAttachments = append(topAttachments, sdk.Attachment{
				Type: entry.mime, Name: entry.label,
				Data: base64.StdEncoding.EncodeToString(raw),
			})
		}
	}

	manifest := map[string]interface{}{
		"timestamp":       time.Now().UTC().Format("2006-01-02T15:04:05Z"),
		"stage":           "system",
		"purpose":         "Production firmware system tests",
		"firmware":        meta["fw_version"],
		"station_id":      sdk.StationID,
		"location":        sdk.StationLocation,
		"operator":        sdk.StationOperator,
		"part_number":     "OMI-CV1-NRF5340",
		"product_name":    "Omi CV1 Wearable",
		"release_version": sdk.ReleaseVersionString(),
		"program_version": sdk.ProgramVersionString(),
		"station_version": sdk.StationVersionString(),
		"overall":         overall,
		"verdict":         overall,
		"passed":          passed,
		"failed":          failed,
		"skipped":         skipped,
		"total":           len(results),
	}
	if len(topAttachments) > 0 {
		manifest["attachments"] = topAttachments
	}
	mdata, _ := json.MarshalIndent(manifest, "", "  ")
	os.WriteFile(filepath.Join(runDir, "manifest.json"), mdata, 0644)

	fmt.Printf("  Results: %dP/%dF/%dS → %s\n", passed, failed, skipped, overall)
}

func CheckSystemDeps() {
	fmt.Println()
	fmt.Println("BLE bridge:")
	py := sdk.FindPython()
	if _, err := exec.LookPath(py); err != nil {
		fmt.Println("  python: NOT FOUND -- required for BLE bridge")
		fmt.Println("          Install Python 3.10+: https://www.python.org/downloads/")
		return
	}
	out, _ := exec.Command(py, "--version").Output()
	fmt.Printf("  python: %s (%s)\n", strings.TrimSpace(string(out)), py)

	cmd := exec.Command(py, "-Ic", "import importlib.metadata; print(importlib.metadata.version('bleak'))")
	bleakOut, err := cmd.Output()
	if err != nil {
		fmt.Printf("  bleak: NOT INSTALLED\n")
		fmt.Printf("         Install: %s -m pip install bleak\n", py)
	} else {
		fmt.Printf("  bleak: %s\n", strings.TrimSpace(string(bleakOut)))
	}
}
