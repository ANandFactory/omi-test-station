package powerprofile

import (
	"context"
	_ "embed"
	"fmt"
	"os/exec"
	"path/filepath"
	"time"

	"omi-test-station/station"
)

//go:embed embed/merged.hex
var appHex []byte

//go:embed embed/merged_CPUNET.hex
var netHex []byte

type powerProfilePhase struct{}

func New() station.Phase { return &powerProfilePhase{} }

func (p *powerProfilePhase) Info() station.PhaseInfo {
	return station.PhaseInfo{
		ID:         "power-profile",
		Name:       "Power Profile",
		FullName:   "Use-Case Power Characterization",
		Stage:      "power-profile",
		Purpose:    "Power Profile — Current draw across operational modes",
		BinaryName: "omi-power-profile",
		Capabilities: station.Capabilities{
			Programmer:    station.Required,
			DUTIdentifier: station.Required,
			BLE:           station.Required,
			AudioOutput:   station.Required,
			PowerProfiler: station.Required,
		},
		AppHex: appHex,
		NetHex: netHex,
		EmbeddedFiles: map[string][]byte{
			"firmware/merged.hex":        appHex,
			"firmware/merged_CPUNET.hex": netHex,
		},
	}
}

type ppState struct {
	ctx          *station.RunContext
	ppk2         station.PowerProfiler
	ble          station.BLEHost
	conn         station.BLEConnection
	audio        station.AudioOutput
	deviceAddr   string
	measurements map[string]*station.PowerSamples
}

var productionBLENames = map[string]bool{
	"Omi":    true,
	"Friend": true,
}

const (
	audioDataUUID       = "19b10001-e8f2-537e-4f6c-d104768a1214"
	powerControlUUID    = "19b10016-e8f2-537e-4f6c-d104768a1214"
	powerCmdPowerOff    = 0x01
	supplyMV            = 4000
	batteryMAH          = 150.0
)

func buildTree(st *ppState) *station.TestNode {
	return &station.TestNode{
		ID:   "power_profile",
		Name: "Power Profile",
		Setup: func(nc *station.NodeCtx) error {
			st.ctx.DetectJLinkIfNeeded()
			st.ppk2 = st.ctx.Instruments.Power
			st.ble = st.ctx.Instruments.BLE
			st.audio = st.ctx.Instruments.Audio
			st.measurements = make(map[string]*station.PowerSamples)
			return nil
		},
		Children: []*station.TestNode{
			preflightNode(st),
			flashNode(st),
			ppk2SetupNode(st),
			measureAdvertisingNode(st),
			bleConnectNode(st),
			measureIdleNode(st),
			measureStreamingNode(st),
			measureOfflineNode(st),
			measureSleepNode(st),
			measureDeepSleepNode(st),
			batteryLifeNode(st),
			ppk2TeardownNode(st),
		},
	}
}

func preflightNode(st *ppState) *station.TestNode {
	return &station.TestNode{
		ID:       "preflight",
		Name:     "Preflight",
		Requires: []station.Capability{station.CapProgrammer},
		Run: func(nc *station.NodeCtx) {
			t0 := time.Now()
			r := station.TestResult{TestID: "setup_preflight", Group: "Setup"}

			id := st.ctx.Instruments.DUTIdentifier
			if id == nil {
				r.Verdict = "FAIL"
				r.Detail = "no DUTIdentifier instrument"
				r.DurationMs = int(time.Since(t0).Milliseconds())
				nc.AddResult(r)
				return
			}

			chipUID := id.ReadChipUID()
			if chipUID == "" {
				r.Verdict = "FAIL"
				r.Detail = "cannot read FICR chip_uid — check J-Link connection"
				r.DurationMs = int(time.Since(t0).Milliseconds())
				nc.AddResult(r)
				return
			}

			serial := id.ReadSerial()
			if serial == "" {
				serial = "UNPROVISIONED-" + chipUID[:8]
			}

			st.ctx.Identity = &station.DeviceIdentity{
				ChipUID: chipUID,
				Serial:  serial,
				Source:  "power-profile",
			}

			if st.ctx.Instruments.Programmer != nil {
				st.ctx.Instruments.Programmer.Reset()
			}

			r.Verdict = "PASS"
			r.Detail = fmt.Sprintf("chip_uid=%s serial=%s", chipUID, serial)
			r.DurationMs = int(time.Since(t0).Milliseconds())
			nc.AddResult(r)
		},
	}
}

func flashNode(st *ppState) *station.TestNode {
	return &station.TestNode{
		ID:       "flash_golden",
		Name:     "Flash Golden Firmware",
		Requires: []station.Capability{station.CapProgrammer},
		Run: func(nc *station.NodeCtx) {
			t0 := time.Now()
			if st.ctx.NoFlash {
				nc.AddResult(station.TestResult{
					TestID: "flash_golden", Group: "Setup", Verdict: "SKIP",
					Detail: "Skipped (--no-flash)", DurationMs: 0,
				})
				return
			}
			r, _ := st.ctx.Flash(appHex, netHex)
			r.Group = "Setup"
			r.DurationMs = int(time.Since(t0).Milliseconds())
			nc.AddResult(r)
		},
	}
}

func ppk2SetupNode(st *ppState) *station.TestNode {
	return &station.TestNode{
		ID:       "ppk2_setup",
		Name:     "PPK2 Setup",
		Requires: []station.Capability{station.CapPower},
		Run: func(nc *station.NodeCtx) {
			t0 := time.Now()
			r := station.TestResult{TestID: "ppk2_setup", Group: "Setup"}

			// PPK2 is already powered on from Open() — just reset for clean state
			if st.ctx.JLink != "" {
				fmt.Println("  Resetting device for clean start...")
				station.RunNrfjprog("--reset", "-f", "NRF53", "--snr", st.ctx.JLink, "--coprocessor", "CP_APPLICATION")
				time.Sleep(3 * time.Second)
			}

			r.Verdict = "PASS"
			r.Detail = fmt.Sprintf("PPK2 at %d mV, device ready", supplyMV)
			r.DurationMs = int(time.Since(t0).Milliseconds())
			nc.AddResult(r)
		},
	}
}

func csvPath(st *ppState, modeNum int, testID string) string {
	if st.ctx.RunDir == "" {
		return ""
	}
	return filepath.Join(st.ctx.RunDir, fmt.Sprintf("mode%d_%s.csv", modeNum, testID))
}

func measureMode(st *ppState, modeNum int, testID, name string, settleSec, durationSec float64, lowerUA, upperUA float64) *station.TestNode {
	label := fmt.Sprintf("Mode %d: %s", modeNum, name)
	return &station.TestNode{
		ID:       testID,
		Name:     label,
		Requires: []station.Capability{station.CapPower},
		Run: func(nc *station.NodeCtx) {
			t0 := time.Now()
			r := station.TestResult{
				TestID:     testID,
				Group:      "Power Profile",
				LowerLimit: int(lowerUA),
				UpperLimit: int(upperUA),
				Comparator: "GELE",
				Units:      "uA",
			}

			csv := csvPath(st, modeNum, testID)
			samples, err := st.ppk2.Measure(settleSec, durationSec, csv)
			if err != nil {
				r.Verdict = "FAIL"
				r.Detail = fmt.Sprintf("Measurement failed: %v", err)
				r.DurationMs = int(time.Since(t0).Milliseconds())
				nc.AddResult(r)
				return
			}

			st.measurements[testID] = samples
			r.Measured = int(samples.MedianUA)
			r.DurationMs = int(time.Since(t0).Milliseconds())

			if samples.MedianUA >= lowerUA && samples.MedianUA <= upperUA {
				r.Verdict = "PASS"
			} else {
				r.Verdict = "FAIL"
			}

			r.Detail = fmt.Sprintf("mean=%.0f uA median=%.0f p95=%.0f min=%.0f max=%.0f (%d samples)",
				samples.MeanUA, samples.MedianUA, samples.P95UA, samples.MinUA, samples.MaxUA, samples.Count)

			fmt.Printf("  %s: %.1f mA (mean), %.1f mA (median), %.1f mA (p95)\n",
				label, samples.MeanUA/1000, samples.MedianUA/1000, samples.P95UA/1000)
			if csv != "" {
				fmt.Printf("    → %s\n", filepath.Base(csv))
			}
			nc.AddResult(r)
		},
	}
}

func measureAdvertisingNode(st *ppState) *station.TestNode {
	return measureMode(st, 1, "power_ble_advertising", "BLE Advertising", 2, 5, 500, 20000)
}

func bleConnectNode(st *ppState) *station.TestNode {
	return &station.TestNode{
		ID:       "ble_connect",
		Name:     "BLE Connect",
		Requires: []station.Capability{station.CapBLE},
		Run: func(nc *station.NodeCtx) {
			t0 := time.Now()
			r := station.TestResult{TestID: "ble_connect", Group: "Setup"}

			fmt.Println("  Scanning for Omi device...")
			devices, err := st.ble.Scan(context.Background(), 15)
			if err != nil {
				r.Verdict = "FAIL"
				r.Detail = fmt.Sprintf("BLE scan failed: %v", err)
				r.DurationMs = int(time.Since(t0).Milliseconds())
				nc.AddResult(r)
				return
			}

			for _, d := range devices {
				if productionBLENames[d.Name] {
					st.deviceAddr = d.Address
					break
				}
			}
			if st.deviceAddr == "" {
				r.Verdict = "FAIL"
				r.Detail = fmt.Sprintf("No Omi device found (%d devices scanned)", len(devices))
				r.DurationMs = int(time.Since(t0).Milliseconds())
				nc.AddResult(r)
				return
			}

			fmt.Printf("  Connecting to %s...\n", st.deviceAddr)
			conn, err := st.ble.Connect(context.Background(), st.deviceAddr)
			if err != nil {
				r.Verdict = "FAIL"
				r.Detail = fmt.Sprintf("BLE connect failed: %v", err)
				r.DurationMs = int(time.Since(t0).Milliseconds())
				nc.AddResult(r)
				return
			}
			st.conn = conn

			_, err = conn.DiscoverServices()
			if err != nil {
				r.Verdict = "FAIL"
				r.Detail = fmt.Sprintf("Service discovery failed: %v", err)
				r.DurationMs = int(time.Since(t0).Milliseconds())
				nc.AddResult(r)
				return
			}

			r.Verdict = "PASS"
			r.Detail = fmt.Sprintf("Connected to %s", st.deviceAddr)
			r.DurationMs = int(time.Since(t0).Milliseconds())
			nc.AddResult(r)
		},
	}
}

func measureIdleNode(st *ppState) *station.TestNode {
	node := measureMode(st, 2, "power_idle_connected", "Idle Connected", 2, 10, 500, 20000)
	node.Requires = []station.Capability{station.CapPower, station.CapBLE}
	return node
}

func measureStreamingNode(st *ppState) *station.TestNode {
	return &station.TestNode{
		ID:       "power_active_streaming",
		Name:     "Mode 3: Active Streaming",
		Requires: []station.Capability{station.CapPower, station.CapBLE, station.CapAudio},
		Run: func(nc *station.NodeCtx) {
			t0 := time.Now()
			r := station.TestResult{
				TestID:     "power_active_streaming",
				Group:      "Power Profile",
				LowerLimit: 2000,
				UpperLimit: 40000,
				Comparator: "GELE",
				Units:      "uA",
			}

			// Kill BLE bridge to free CoreBluetooth for direct bleak
			fmt.Println("  Killing BLE bridge for exclusive CoreBluetooth access...")
			exec.Command("pkill", "-f", "ble_bridge.py").Run()
			time.Sleep(2 * time.Second)

			// Reset device for clean BLE state
			if st.ctx.JLink != "" {
				station.RunNrfjprog("--reset", "-f", "NRF53", "--snr", st.ctx.JLink)
				time.Sleep(5 * time.Second)
			}

			// Direct bleak subscriber — connects and subscribes to audio notifications
			fmt.Println("  Connecting BLE + subscribing to audio via direct bleak...")
			notifyScript := fmt.Sprintf(`import asyncio,sys; from bleak import BleakScanner, BleakClient
async def main():
    t=None
    def cb(d,a):
        nonlocal t
        if(a.local_name or'')in('Omi','Friend')and not t:t=d.address
    s=BleakScanner(detection_callback=cb);await s.start()
    for _ in range(40):
        if t:break
        await asyncio.sleep(0.5)
    await s.stop()
    if not t:print("NOTFOUND",flush=True);return
    async with BleakClient(t,timeout=15)as c:
        n=0
        def on_data(s,d):
            nonlocal n;n+=1
        await c.start_notify('%s',on_data)
        print("SUBSCRIBED",flush=True)
        await asyncio.sleep(%d)
        await c.stop_notify('%s')
    print(f"OK frames={n}",flush=True)
asyncio.run(main())`, audioDataUUID, 35, audioDataUUID)

			bleCmd := exec.Command("python3", "-I", "-c", notifyScript)
			bleCmd.Start()
			time.Sleep(15 * time.Second) // 10s scan + 5s connect/subscribe buffer

			// Wake T5838 from AAD sleep with wake tone
			wakePath := station.EmbeddedAudioPath("aad_wake_tone.wav")
			if wakePath != "" {
				st.audio.PlayFile(wakePath)
				time.Sleep(3 * time.Second)
				st.audio.Stop()
			}

			// Play speech and measure during streaming
			speechPath := station.EmbeddedAudioPath("conv_speech_10s.wav")
			if speechPath != "" {
				st.audio.PlayFile(speechPath)
			}

			csv := csvPath(st, 3, "power_active_streaming")
			samples, err := st.ppk2.Measure(2, 10, csv)
			st.audio.Stop()
			bleCmd.Wait()

			if err != nil {
				r.Verdict = "FAIL"
				r.Detail = fmt.Sprintf("Measurement failed: %v", err)
				r.DurationMs = int(time.Since(t0).Milliseconds())
				nc.AddResult(r)
				return
			}

			st.measurements["power_active_streaming"] = samples
			r.Measured = int(samples.MedianUA)
			r.DurationMs = int(time.Since(t0).Milliseconds())

			if samples.MedianUA >= 2000 && samples.MedianUA <= 40000 {
				r.Verdict = "PASS"
			} else {
				r.Verdict = "FAIL"
			}

			r.Detail = fmt.Sprintf("mean=%.0f uA median=%.0f p95=%.0f min=%.0f max=%.0f (%d samples)",
				samples.MeanUA, samples.MedianUA, samples.P95UA, samples.MinUA, samples.MaxUA, samples.Count)
			fmt.Printf("  Mode 3: Active Streaming: %.1f mA (mean), %.1f mA (median)\n",
				samples.MeanUA/1000, samples.MedianUA/1000)
			if csv != "" {
				fmt.Printf("    → %s\n", filepath.Base(csv))
			}
			nc.AddResult(r)
		},
	}
}

func measureOfflineNode(st *ppState) *station.TestNode {
	return &station.TestNode{
		ID:       "power_offline_recording",
		Name:     "Mode 4: Offline Recording",
		Requires: []station.Capability{station.CapPower, station.CapAudio},
		Run: func(nc *station.NodeCtx) {
			t0 := time.Now()
			r := station.TestResult{
				TestID:     "power_offline_recording",
				Group:      "Power Profile",
				LowerLimit: 1000,
				UpperLimit: 30000,
				Comparator: "GELE",
				Units:      "uA",
			}

			// Reset device so it boots with no BLE connection — this is offline mode
			if st.ctx.JLink != "" {
				fmt.Println("  Resetting device for offline mode (no BLE)...")
				station.RunNrfjprog("--reset", "-f", "NRF53", "--snr", st.ctx.JLink)
				time.Sleep(5 * time.Second)
			}

			// Wake from AAD + play speech for offline recording
			wakePath := station.EmbeddedAudioPath("aad_wake_tone.wav")
			if wakePath != "" {
				st.audio.PlayFile(wakePath)
				time.Sleep(3 * time.Second)
				st.audio.Stop()
			}

			speechPath := station.EmbeddedAudioPath("conv_speech_10s.wav")
			if speechPath != "" {
				st.audio.PlayFile(speechPath)
			}

			csv := csvPath(st, 4, "power_offline_recording")
			samples, err := st.ppk2.Measure(2, 10, csv)
			st.audio.Stop()

			if err != nil {
				r.Verdict = "FAIL"
				r.Detail = fmt.Sprintf("Measurement failed: %v", err)
				r.DurationMs = int(time.Since(t0).Milliseconds())
				nc.AddResult(r)
				return
			}

			st.measurements["power_offline_recording"] = samples
			r.Measured = int(samples.MedianUA)
			r.DurationMs = int(time.Since(t0).Milliseconds())

			if samples.MedianUA >= 1000 && samples.MedianUA <= 30000 {
				r.Verdict = "PASS"
			} else {
				r.Verdict = "FAIL"
			}

			r.Detail = fmt.Sprintf("mean=%.0f uA median=%.0f p95=%.0f min=%.0f max=%.0f (%d samples)",
				samples.MeanUA, samples.MedianUA, samples.P95UA, samples.MinUA, samples.MaxUA, samples.Count)
			fmt.Printf("  Mode 4: Offline Recording: %.1f mA (mean), %.1f mA (median)\n",
				samples.MeanUA/1000, samples.MedianUA/1000)
			if csv != "" {
				fmt.Printf("    → %s\n", filepath.Base(csv))
			}
			nc.AddResult(r)
		},
	}
}

func measureSleepNode(st *ppState) *station.TestNode {
	return &station.TestNode{
		ID:       "power_sleep",
		Name:     "Mode 5: Sleep (AAD)",
		Requires: []station.Capability{station.CapPower},
		Run: func(nc *station.NodeCtx) {
			t0 := time.Now()
			r := station.TestResult{
				TestID:     "power_sleep",
				Group:      "Power Profile",
				LowerLimit: 5,
				UpperLimit: 5000,
				Comparator: "GELE",
				Units:      "uA",
			}

			// Device should be in idle/advertising state from previous modes.
			// Wait 15s silence for AAD to enter low-power filtering mode.
			fmt.Println("  Waiting 15s for AAD sleep...")
			time.Sleep(15 * time.Second)

			csv := csvPath(st, 5, "power_sleep")
			samples, err := st.ppk2.Measure(2, 10, csv)
			if err != nil {
				r.Verdict = "FAIL"
				r.Detail = fmt.Sprintf("Measurement failed: %v", err)
				r.DurationMs = int(time.Since(t0).Milliseconds())
				nc.AddResult(r)
				return
			}

			st.measurements["power_sleep"] = samples
			r.Measured = int(samples.MedianUA)
			r.DurationMs = int(time.Since(t0).Milliseconds())

			if samples.MedianUA >= 5 && samples.MedianUA <= 5000 {
				r.Verdict = "PASS"
			} else {
				r.Verdict = "FAIL"
			}

			r.Detail = fmt.Sprintf("mean=%.0f uA median=%.0f p95=%.0f min=%.0f max=%.0f (%d samples)",
				samples.MeanUA, samples.MedianUA, samples.P95UA, samples.MinUA, samples.MaxUA, samples.Count)
			fmt.Printf("  Mode 5: Sleep (AAD): %.1f mA (mean), %.1f mA (median)\n",
				samples.MeanUA/1000, samples.MedianUA/1000)
			if csv != "" {
				fmt.Printf("    → %s\n", filepath.Base(csv))
			}
			nc.AddResult(r)
		},
	}
}

func measureDeepSleepNode(st *ppState) *station.TestNode {
	return &station.TestNode{
		ID:       "power_deep_sleep",
		Name:     "Mode 6: Deep Sleep (SYSTEM_OFF)",
		Requires: []station.Capability{station.CapPower},
		Run: func(nc *station.NodeCtx) {
			t0 := time.Now()
			r := station.TestResult{
				TestID:     "power_deep_sleep",
				Group:      "Power Profile",
				LowerLimit: 1,
				UpperLimit: 1000,
				Comparator: "GELE",
				Units:      "uA",
			}

			// Reset device first so it's in a clean advertising state
			if st.ctx.JLink != "" {
				fmt.Println("  Resetting device for deep sleep test...")
				station.RunNrfjprog("--reset", "-f", "NRF53", "--snr", st.ctx.JLink, "--coprocessor", "CP_APPLICATION")
				time.Sleep(5 * time.Second)
			}

			// Connect via BLE and send POWER_OFF command — triggers firmware's
			// proper shutdown: nRF7002 hibernate, T5838 disable, SYSTEM_OFF.
			fmt.Println("  Sending BLE POWER_OFF for firmware-managed SYSTEM_OFF...")
			powerOffScript := fmt.Sprintf(`import asyncio,sys
from bleak import BleakScanner, BleakClient
async def main():
    t=None
    def cb(d,a):
        nonlocal t
        if(a.local_name or'')in('Omi','Friend')and not t:t=d.address
    s=BleakScanner(detection_callback=cb);await s.start()
    for _ in range(30):
        if t:break
        await asyncio.sleep(0.5)
    await s.stop()
    if not t:print("NOTFOUND",flush=True);sys.exit(1)
    async with BleakClient(t,timeout=15)as c:
        await c.write_gatt_char('%s',bytes([%d]))
        print("POWEROFF_SENT",flush=True)
asyncio.run(main())`, powerControlUUID, powerCmdPowerOff)

			out, err := exec.Command("python3", "-I", "-c", powerOffScript).CombinedOutput()
			outStr := string(out)
			if err != nil {
				r.Verdict = "FAIL"
				r.Detail = fmt.Sprintf("BLE power-off failed: %v — %s", err, outStr)
				r.DurationMs = int(time.Since(t0).Milliseconds())
				nc.AddResult(r)
				return
			}

			// Release J-Link debug connection — SWD prevents true SYSTEM_OFF
			exec.Command("pkill", "-9", "jlinkarm_nrf_worker").Run()
			fmt.Println("  Device powered off, measuring deep sleep...")
			time.Sleep(5 * time.Second)

			csv := csvPath(st, 6, "power_deep_sleep")
			samples, err := st.ppk2.Measure(2, 10, csv)
			if err != nil {
				r.Verdict = "FAIL"
				r.Detail = fmt.Sprintf("Measurement failed: %v", err)
				r.DurationMs = int(time.Since(t0).Milliseconds())
				nc.AddResult(r)
				return
			}

			st.measurements["power_deep_sleep"] = samples
			r.Measured = int(samples.MedianUA)
			r.DurationMs = int(time.Since(t0).Milliseconds())

			if samples.MedianUA >= 1 && samples.MedianUA <= 1000 {
				r.Verdict = "PASS"
			} else {
				r.Verdict = "FAIL"
			}

			r.Detail = fmt.Sprintf("mean=%.0f uA median=%.0f p95=%.0f min=%.0f max=%.0f (%d samples)",
				samples.MeanUA, samples.MedianUA, samples.P95UA, samples.MinUA, samples.MaxUA, samples.Count)
			fmt.Printf("  Mode 6: Deep Sleep: %.1f uA (mean), %.1f uA (median)\n",
				samples.MeanUA, samples.MedianUA)
			if csv != "" {
				fmt.Printf("    → %s\n", filepath.Base(csv))
			}
			nc.AddResult(r)
		},
	}
}

func batteryLifeNode(st *ppState) *station.TestNode {
	return &station.TestNode{
		ID:   "power_battery_life",
		Name: "Battery Life Estimate",
		Run: func(nc *station.NodeCtx) {
			t0 := time.Now()
			r := station.TestResult{
				TestID:     "power_battery_life",
				Group:      "Power Profile",
				LowerLimit: 1,
				UpperLimit: 500,
				Comparator: "GELE",
				Units:      "hours",
			}

			weights := map[string]float64{
				"power_ble_advertising":   0.05,
				"power_idle_connected":    0.10,
				"power_active_streaming":  0.30,
				"power_offline_recording": 0.10,
				"power_sleep":             0.15,
				"power_deep_sleep":        0.30,
			}

			weightedUA := 0.0
			measured := 0
			for mode, weight := range weights {
				if s, ok := st.measurements[mode]; ok {
					weightedUA += s.MedianUA * weight
					measured++
				}
			}

			if measured == 0 {
				r.Verdict = "SKIP"
				r.Detail = "No measurements available"
				r.DurationMs = int(time.Since(t0).Milliseconds())
				nc.AddResult(r)
				return
			}

			weightedMA := weightedUA / 1000.0
			hours := batteryMAH / weightedMA

			r.Measured = int(hours)
			r.DurationMs = int(time.Since(t0).Milliseconds())

			if hours >= 1 && hours <= 500 {
				r.Verdict = "PASS"
			} else {
				r.Verdict = "FAIL"
			}

			r.Detail = fmt.Sprintf("%.1f hours (weighted avg %.3f mA, %d mAh battery, %d/%d modes)",
				hours, weightedMA, int(batteryMAH), measured, len(weights))
			fmt.Printf("  Battery Life: %.1f hours (weighted avg %.3f mA)\n", hours, weightedMA)
			nc.AddResult(r)
		},
	}
}

func ppk2TeardownNode(st *ppState) *station.TestNode {
	return &station.TestNode{
		ID:   "ppk2_teardown",
		Name: "PPK2 Teardown",
		Run: func(nc *station.NodeCtx) {
			if st.conn != nil {
				st.conn.Disconnect()
				st.conn = nil
			}
			// PPK2 stays powered — instrument Close() handles shutdown
		},
	}
}

func (p *powerProfilePhase) Run(ctx *station.RunContext) (*station.PhaseResult, error) {
	info := p.Info()

	if err := ctx.CreateRunDir(info.ID); err != nil {
		return &station.PhaseResult{Meta: map[string]string{}}, fmt.Errorf("create run dir: %w", err)
	}
	ctx.PrintHeader(info.Name, info.FullName)

	ctx.ContinueOnFail = true
	st := &ppState{ctx: ctx}
	nc := station.NewNodeCtx(ctx)
	tree := buildTree(st)
	nr := station.Walk(tree, nc)

	passed, failed, skipped := station.Summarize(nc.Results)
	fmt.Printf("\nPower Profile: %dP/%dF/%dS (verdict: %s, %s)\n",
		passed, failed, skipped, nr.Verdict, nr.Duration.Truncate(time.Millisecond))

	result := &station.PhaseResult{
		Results:    nc.Results,
		Meta:       nc.Meta,
		GroupOrder: []string{"Setup", "Power Profile"},
	}

	var err error
	if nr.Verdict == "FAIL" {
		err = fmt.Errorf("power profile: %d tests failed", failed)
	}
	return result, err
}

func (p *powerProfilePhase) Doctor() {
	fmt.Println("=== Power Profile Prerequisites ===")
	fmt.Println("  PPK2: checking ppk2_api...")
	if err := exec.Command("python3", "-c", "import ppk2_api").Run(); err == nil {
		fmt.Println("  PPK2: ppk2_api available")
	} else {
		fmt.Println("  PPK2: ppk2_api NOT found — pip install ppk2-api")
	}
}
