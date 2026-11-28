package powerprofile

import (
	"context"
	_ "embed"
	"encoding/base64"
	"fmt"
	"os"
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
	audioDataUUID    = "19b10001-e8f2-537e-4f6c-d104768a1214"
	powerControlUUID = "19b10016-e8f2-537e-4f6c-d104768a1214"
	powerCmdPowerOff = 0x01
	supplyMV         = 4000
	batteryMAH       = 150.0
)

func generateGraph(csvPath, pngPath, title, color string, yUnit string) error {
	script := fmt.Sprintf(`import matplotlib;matplotlib.use('Agg')
import matplotlib.pyplot as plt, numpy as np, os
data=np.loadtxt(%q,delimiter=',',skiprows=1)
t_us=data[:,0];cur=data[:,1]
step=max(1,len(t_us)//10000)
t_s=t_us[::step]/1e6
valid=cur[(cur>0)&(cur<=100000)]
div=1 if %q=='uA' else 1000
unit=%q
cur_ds=cur[::step]/div
mean_v=np.mean(valid)/div;median_v=np.median(valid)/div
p5_v=np.percentile(valid,5)/div;p95_v=np.percentile(valid,95)/div
fig,ax=plt.subplots(figsize=(12,5))
ax.plot(t_s,cur_ds,color=%q,alpha=0.5,linewidth=0.3,rasterized=True)
ax.axhline(y=mean_v,color='red',linestyle='--',linewidth=1.5,label=f'Mean: {mean_v:.1f} {unit}')
ax.axhline(y=median_v,color='green',linestyle='-',linewidth=1.5,label=f'Median: {median_v:.1f} {unit}')
ax.axhline(y=p95_v,color='orange',linestyle=':',linewidth=1,label=f'P95: {p95_v:.1f} {unit}')
ax.set_title(%q+f'  ({len(valid):,} samples @ 100K/s)',fontsize=13,fontweight='bold')
ax.set_xlabel('Time (s)',fontsize=11);ax.set_ylabel(f'Current ({unit})',fontsize=11)
ax.legend(loc='upper right',fontsize=9,framealpha=0.9);ax.grid(True,alpha=0.3);ax.set_ylim(bottom=0)
if unit=='uA':ax.set_ylim(0,max(500,p95_v*1.2))
stats=f'Min: {np.min(valid)/div:.1f} {unit}\nMax: {np.max(valid)/div:.1f} {unit}\nStdev: {np.std(valid)/div:.1f} {unit}'
ax.text(0.02,0.95,stats,transform=ax.transAxes,fontsize=8,verticalalignment='top',bbox=dict(boxstyle='round',facecolor='wheat',alpha=0.8))
plt.tight_layout();plt.savefig(%q,dpi=150,bbox_inches='tight',facecolor='white');plt.close()
`, csvPath, yUnit, yUnit, color, title, pngPath)
	out, err := exec.Command("python3", "-I", "-c", script).CombinedOutput()
	if err != nil {
		return fmt.Errorf("graph: %v — %s", err, string(out))
	}
	return nil
}

func attachGraph(r *station.TestResult, pngPath string) {
	data, err := os.ReadFile(pngPath)
	if err != nil {
		return
	}
	r.Attachments = append(r.Attachments, station.Attachment{
		Type: "image/png",
		Name: filepath.Base(pngPath),
		Data: base64.StdEncoding.EncodeToString(data),
	})
}

func attachCSVStats(r *station.TestResult, s *station.PowerSamples, csvPath string) {
	summary := fmt.Sprintf("Mean: %.1f uA (%.3f mA)\nMedian: %.1f uA (%.3f mA)\nP5: %.1f uA\nP95: %.1f uA\nP99: %.1f uA\nMin: %.1f uA\nMax: %.1f uA\nStdev: %.1f uA\nSamples: %d\nCSV: %s",
		s.MeanUA, s.MeanUA/1000, s.MedianUA, s.MedianUA/1000,
		s.P5UA, s.P95UA, s.P99UA, s.MinUA, s.MaxUA, s.StdevUA, s.Count,
		filepath.Base(csvPath))
	r.Attachments = append(r.Attachments, station.Attachment{
		Type: "text/plain",
		Name: "power_stats.txt",
		Data: summary,
	})
}

func generateOverviewGraph(runDir, pngPath string) {
	script := fmt.Sprintf(`import matplotlib;matplotlib.use('Agg')
import matplotlib.pyplot as plt,numpy as np,os,glob
run_dir=%q
csvs=sorted(glob.glob(os.path.join(run_dir,'mode*.csv')))
modes={'mode1':('Mode 1: BLE Advertising','#2196F3'),'mode2':('Mode 2: Idle Connected','#4CAF50'),
'mode3':('Mode 3: Active Streaming','#FF9800'),'mode4':('Mode 4: Offline Recording','#9C27B0'),
'mode5':('Mode 5: Sleep (AAD)','#00BCD4'),'mode6':('Mode 6: Deep Sleep','#607D8B')}
fig,axes=plt.subplots(3,2,figsize=(16,14))
fig.suptitle('Omi CV1 Power Profile — All Operation Modes',fontsize=16,fontweight='bold',y=0.98)
for i,csv_path in enumerate(csvs):
    bn=os.path.basename(csv_path).split('_')[0]
    title,color=modes.get(bn,(bn,'#333'))
    ax=axes[i//2][i%%2]
    data=np.loadtxt(csv_path,delimiter=',',skiprows=1)
    t_us=data[:,0];cur=data[:,1]
    step=max(1,len(t_us)//5000);t_s=t_us[::step]/1e6
    valid=cur[(cur>0)&(cur<=100000)]
    is_deep=bn=='mode6';unit='uA' if is_deep else 'mA';div=1 if is_deep else 1000
    mean_v=np.mean(valid)/div;median_v=np.median(valid)/div
    ax.plot(t_s,cur[::step]/div,color=color,alpha=0.4,linewidth=0.3,rasterized=True)
    ax.axhline(y=mean_v,color='red',linestyle='--',linewidth=1.2,label=f'Mean: {mean_v:.1f} {unit}')
    ax.axhline(y=median_v,color='green',linestyle='-',linewidth=1.2,label=f'Median: {median_v:.1f} {unit}')
    ax.set_title(title,fontsize=12,fontweight='bold')
    ax.set_xlabel('Time (s)');ax.set_ylabel(f'Current ({unit})')
    ax.legend(loc='upper right',fontsize=8);ax.grid(True,alpha=0.3);ax.set_ylim(bottom=0)
    if is_deep:ax.set_ylim(0,500)
plt.tight_layout(rect=[0,0,1,0.96])
plt.savefig(%q,dpi=150,bbox_inches='tight',facecolor='white');plt.close()
`, runDir, pngPath)
	exec.Command("python3", "-I", "-c", script).Run()
}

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
			shelfLifeNode(st),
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

var modeColors = map[int]string{
	1: "#2196F3", 2: "#4CAF50", 3: "#FF9800",
	4: "#9C27B0", 5: "#00BCD4", 6: "#607D8B",
}

func csvPath(st *ppState, modeNum int, testID string) string {
	if st.ctx.RunDir == "" {
		return ""
	}
	return filepath.Join(st.ctx.RunDir, fmt.Sprintf("mode%d_%s.csv", modeNum, testID))
}

func graphPath(st *ppState, modeNum int) string {
	if st.ctx.RunDir == "" {
		return ""
	}
	return filepath.Join(st.ctx.RunDir, fmt.Sprintf("mode%d_graph.png", modeNum))
}

func measureAndAttach(st *ppState, r *station.TestResult, modeNum int, label string, settleSec, durationSec float64, samples *station.PowerSamples, csv string) {
	yUnit := "mA"
	if modeNum == 6 {
		yUnit = "uA"
	}
	png := graphPath(st, modeNum)
	if csv != "" && png != "" {
		if err := generateGraph(csv, png, label, modeColors[modeNum], yUnit); err == nil {
			attachGraph(r, png)
		}
	}
	if samples != nil && csv != "" {
		attachCSVStats(r, samples, csv)
	}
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
			r.Measured = int(samples.MeanUA)
			r.DurationMs = int(time.Since(t0).Milliseconds())

			if samples.MeanUA >= lowerUA && samples.MeanUA <= upperUA {
				r.Verdict = "PASS"
			} else {
				r.Verdict = "FAIL"
			}

			r.Detail = fmt.Sprintf("mean=%.0f median=%.0f p5=%.0f p95=%.0f min=%.0f max=%.0f stdev=%.0f uA (%d samples)",
				samples.MeanUA, samples.MedianUA, samples.P5UA, samples.P95UA, samples.MinUA, samples.MaxUA, samples.StdevUA, samples.Count)

			measureAndAttach(st, &r, modeNum, label, settleSec, durationSec, samples, csv)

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
	return measureMode(st, 1, "power_ble_advertising", "BLE Advertising", 2, 5, 4481, 6722)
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
	node := measureMode(st, 2, "power_idle_connected", "Idle Connected", 2, 10, 2491, 3736)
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
				LowerLimit: 4379,
				UpperLimit: 6569,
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
			r.Measured = int(samples.MeanUA)
			r.DurationMs = int(time.Since(t0).Milliseconds())

			if samples.MeanUA >= 4379 && samples.MeanUA <= 6569 {
				r.Verdict = "PASS"
			} else {
				r.Verdict = "FAIL"
			}

			r.Detail = fmt.Sprintf("mean=%.0f median=%.0f p5=%.0f p95=%.0f min=%.0f max=%.0f stdev=%.0f uA (%d samples)",
				samples.MeanUA, samples.MedianUA, samples.P5UA, samples.P95UA, samples.MinUA, samples.MaxUA, samples.StdevUA, samples.Count)

			measureAndAttach(st, &r, 3, "Mode 3: Active Streaming", 2, 10, samples, csv)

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
				LowerLimit: 4430,
				UpperLimit: 6645,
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
			r.Measured = int(samples.MeanUA)
			r.DurationMs = int(time.Since(t0).Milliseconds())

			if samples.MeanUA >= 4430 && samples.MeanUA <= 6645 {
				r.Verdict = "PASS"
			} else {
				r.Verdict = "FAIL"
			}

			r.Detail = fmt.Sprintf("mean=%.0f median=%.0f p5=%.0f p95=%.0f min=%.0f max=%.0f stdev=%.0f uA (%d samples)",
				samples.MeanUA, samples.MedianUA, samples.P5UA, samples.P95UA, samples.MinUA, samples.MaxUA, samples.StdevUA, samples.Count)

			measureAndAttach(st, &r, 4, "Mode 4: Offline Recording", 2, 10, samples, csv)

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
				LowerLimit: 2217,
				UpperLimit: 3325,
				Comparator: "GELE",
				Units:      "uA",
			}

			// Poll until AAD enters low-power mode (mean < 4000 uA).
			// AAD hold time is firmware-dependent; fixed waits are unreliable.
			fmt.Println("  Waiting for AAD sleep (polling current)...")
			sleepConfirmed := false
			for attempt := 0; attempt < 9; attempt++ {
				time.Sleep(10 * time.Second)
				probe, err := st.ppk2.Measure(1, 3, "")
				if err != nil {
					continue
				}
				fmt.Printf("    probe %d: %.0f uA\n", attempt+1, probe.MeanUA)
				if probe.MeanUA < 4000 {
					sleepConfirmed = true
					break
				}
			}
			if !sleepConfirmed {
				fmt.Println("    WARNING: AAD did not enter sleep within 90s")
			}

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
			r.Measured = int(samples.MeanUA)
			r.DurationMs = int(time.Since(t0).Milliseconds())

			if samples.MeanUA >= 2217 && samples.MeanUA <= 3325 {
				r.Verdict = "PASS"
			} else {
				r.Verdict = "FAIL"
			}

			r.Detail = fmt.Sprintf("mean=%.0f median=%.0f p5=%.0f p95=%.0f min=%.0f max=%.0f stdev=%.0f uA (%d samples)",
				samples.MeanUA, samples.MedianUA, samples.P5UA, samples.P95UA, samples.MinUA, samples.MaxUA, samples.StdevUA, samples.Count)

			measureAndAttach(st, &r, 5, "Mode 5: Sleep (AAD)", 2, 10, samples, csv)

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
				LowerLimit: 191,
				UpperLimit: 287,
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
			r.Measured = int(samples.MeanUA)
			r.DurationMs = int(time.Since(t0).Milliseconds())

			if samples.MeanUA >= 191 && samples.MeanUA <= 287 {
				r.Verdict = "PASS"
			} else {
				r.Verdict = "FAIL"
			}

			r.Detail = fmt.Sprintf("mean=%.0f median=%.0f p5=%.0f p95=%.0f min=%.0f max=%.0f stdev=%.0f uA (%d samples)",
				samples.MeanUA, samples.MedianUA, samples.P5UA, samples.P95UA, samples.MinUA, samples.MaxUA, samples.StdevUA, samples.Count)

			measureAndAttach(st, &r, 6, "Mode 6: Deep Sleep (SYSTEM_OFF)", 2, 10, samples, csv)

			fmt.Printf("  Mode 6: Deep Sleep: %.1f uA (mean), %.1f uA (median)\n",
				samples.MeanUA, samples.MedianUA)
			if csv != "" {
				fmt.Printf("    → %s\n", filepath.Base(csv))
			}
			nc.AddResult(r)
		},
	}
}

type usageProfile struct {
	Name       string
	Desc       string  // who this person is
	ActiveH    float64 // hours of active use per day
	DaysPerWk  int
	Weights    map[string]float64
}

var customerProfiles = []usageProfile{
	{
		Name: "Power User", ActiveH: 16, DaysPerWk: 7,
		Desc: "Founders, executives, salespeople. Wears Omi all day in back-to-back meetings, calls, and brainstorms. 16h/day, 7 days/week.",
		Weights: map[string]float64{
			"power_ble_advertising": 0.02, "power_idle_connected": 0.10,
			"power_active_streaming": 0.35, "power_offline_recording": 0.08,
			"power_sleep": 0.25, "power_deep_sleep": 0.20,
		},
	},
	{
		Name: "Daily Professional", ActiveH: 8, DaysPerWk: 5,
		Desc: "Engineers, managers, knowledge workers. Wears Omi during work hours for meetings and desk conversations. 8h/day, 5 days/week.",
		Weights: map[string]float64{
			"power_ble_advertising": 0.03, "power_idle_connected": 0.15,
			"power_active_streaming": 0.27, "power_offline_recording": 0.05,
			"power_sleep": 0.30, "power_deep_sleep": 0.20,
		},
	},
	{
		Name: "Regular User", ActiveH: 4, DaysPerWk: 5,
		Desc: "Students, researchers, journalists. Uses Omi for lectures, interviews, or note-taking sessions. 4h/day, 5 days/week.",
		Weights: map[string]float64{
			"power_ble_advertising": 0.02, "power_idle_connected": 0.10,
			"power_active_streaming": 0.20, "power_offline_recording": 0.05,
			"power_sleep": 0.18, "power_deep_sleep": 0.45,
		},
	},
	{
		Name: "Casual User", ActiveH: 2, DaysPerWk: 3,
		Desc: "Hobbyists, personal journalers, occasional meeting-goers. Uses Omi a few times per week. 2h/day, 3 days/week.",
		Weights: map[string]float64{
			"power_ble_advertising": 0.02, "power_idle_connected": 0.05,
			"power_active_streaming": 0.08, "power_offline_recording": 0.02,
			"power_sleep": 0.08, "power_deep_sleep": 0.75,
		},
	},
}

func computeProfileHours(profile usageProfile, measurements map[string]*station.PowerSamples) (float64, float64) {
	weightedUA := 0.0
	for mode, weight := range profile.Weights {
		if s, ok := measurements[mode]; ok {
			weightedUA += s.MeanUA * weight
		}
	}
	if weightedUA == 0 {
		return 0, 0
	}
	weightedMA := weightedUA / 1000.0
	hours := batteryMAH / weightedMA
	return hours, weightedMA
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
				LowerLimit: 28,
				UpperLimit: 42,
				Comparator: "GELE",
				Units:      "hours",
			}

			if len(st.measurements) == 0 {
				r.Verdict = "SKIP"
				r.Detail = "No measurements available"
				r.DurationMs = int(time.Since(t0).Milliseconds())
				nc.AddResult(r)
				return
			}

			// Primary metric: Regular profile (office, 8h/day)
			regularProfile := customerProfiles[1]
			hours, weightedMA := computeProfileHours(regularProfile, st.measurements)

			r.Measured = int(hours)
			r.DurationMs = int(time.Since(t0).Milliseconds())

			if hours >= 28 && hours <= 42 {
				r.Verdict = "PASS"
			} else {
				r.Verdict = "FAIL"
			}

			r.Detail = fmt.Sprintf("%.1f hours (weighted avg %.3f mA, %d mAh battery)",
				hours, weightedMA, int(batteryMAH))

			// Build breakdown with all customer profiles
			modeNames := map[string]string{
				"power_ble_advertising":   "Mode 1: BLE Advertising",
				"power_idle_connected":    "Mode 2: Idle Connected",
				"power_active_streaming":  "Mode 3: Active Streaming",
				"power_offline_recording": "Mode 4: Offline Recording",
				"power_sleep":             "Mode 5: Sleep (AAD)",
				"power_deep_sleep":        "Mode 6: Deep Sleep (SYSTEM_OFF)",
			}

			breakdown := fmt.Sprintf("Battery: %d mAh\n\n", int(batteryMAH))
			breakdown += "=== Measured Power Per Mode ===\n"
			for _, id := range []string{"power_ble_advertising", "power_idle_connected", "power_active_streaming", "power_offline_recording", "power_sleep", "power_deep_sleep"} {
				if s, ok := st.measurements[id]; ok {
					breakdown += fmt.Sprintf("  %-35s %.0f uA (%.3f mA)\n", modeNames[id], s.MeanUA, s.MeanUA/1000)
				}
			}

			breakdown += "\n=== Customer Usage Profiles ===\n"
			for _, p := range customerProfiles {
				h, ma := computeProfileHours(p, st.measurements)
				days := h / float64(p.ActiveH)
				if p.ActiveH == 0 {
					days = h / 24.0
				}
				breakdown += fmt.Sprintf("\n  %s\n", p.Name)
				breakdown += fmt.Sprintf("    %s\n", p.Desc)
				breakdown += fmt.Sprintf("    Battery life: %.1f hours (%.3f mA avg) = %.1f days\n", h, ma, days)
				breakdown += fmt.Sprintf("    %-33s %7s  %5s\n", "Mode", "h/day", "Share")
				breakdown += fmt.Sprintf("    %-33s %7s  %5s\n", "---", "---", "---")
				for _, id := range []string{"power_ble_advertising", "power_idle_connected", "power_active_streaming", "power_offline_recording", "power_sleep", "power_deep_sleep"} {
					if w, ok := p.Weights[id]; ok && w > 0 {
						hPerDay := 24.0 * w
						breakdown += fmt.Sprintf("    %-33s %5.1fh  %4.0f%%\n", modeNames[id], hPerDay, w*100)
					}
				}
			}

			// Manufacturing shelf life
			if ds, ok := st.measurements["power_deep_sleep"]; ok {
				shelfH := batteryMAH / (ds.MeanUA / 1000.0)
				shelfDays := shelfH / 24.0
				breakdown += fmt.Sprintf("\n=== Manufacturing: Shipping Shelf Life ===\n")
				breakdown += fmt.Sprintf("  Deep sleep current: %.0f uA (%.3f mA)\n", ds.MeanUA, ds.MeanUA/1000)
				breakdown += fmt.Sprintf("  Shelf life: %.0f hours (%.1f days)\n", shelfH, shelfDays)
				breakdown += fmt.Sprintf("  Minimum required: 14 days (2-week shipping)\n")
			}

			r.Attachments = append(r.Attachments, station.Attachment{
				Type: "text/plain", Name: "battery_life_breakdown.txt", Data: breakdown,
			})

			// Generate overview graph
			if st.ctx.RunDir != "" {
				overviewPng := filepath.Join(st.ctx.RunDir, "power_profile_overview.png")
				generateOverviewGraph(st.ctx.RunDir, overviewPng)
				attachGraph(&r, overviewPng)
			}

			// Print summary with all profiles
			fmt.Printf("  Battery Life: %.1f hours (weighted avg %.3f mA)\n", hours, weightedMA)
			for _, p := range customerProfiles {
				h, _ := computeProfileHours(p, st.measurements)
				days := h / float64(p.ActiveH)
				fmt.Printf("    %-25s %5.1fh = %.1f days (%dh/day, %dd/wk)\n",
					p.Name, h, days, int(p.ActiveH), p.DaysPerWk)
			}
			nc.AddResult(r)
		},
	}
}

func shelfLifeNode(st *ppState) *station.TestNode {
	return &station.TestNode{
		ID:   "power_shelf_life",
		Name: "Shipping Shelf Life",
		Run: func(nc *station.NodeCtx) {
			t0 := time.Now()
			r := station.TestResult{
				TestID:     "power_shelf_life",
				Group:      "Power Profile",
				LowerLimit: 14,
				Comparator: "GE",
				Units:      "days",
			}

			ds, ok := st.measurements["power_deep_sleep"]
			if !ok {
				r.Verdict = "SKIP"
				r.Detail = "Deep sleep measurement not available"
				r.DurationMs = int(time.Since(t0).Milliseconds())
				nc.AddResult(r)
				return
			}

			shelfH := batteryMAH / (ds.MeanUA / 1000.0)
			shelfDays := shelfH / 24.0

			r.Measured = int(shelfDays)
			r.DurationMs = int(time.Since(t0).Milliseconds())

			if shelfDays >= 14 {
				r.Verdict = "PASS"
			} else {
				r.Verdict = "FAIL"
			}

			r.Detail = fmt.Sprintf("%.1f days (%.0f hours at %.0f uA deep sleep, %d mAh battery)",
				shelfDays, shelfH, ds.MeanUA, int(batteryMAH))

			fmt.Printf("  Shipping Shelf Life: %.1f days (deep sleep at %.0f uA)\n", shelfDays, ds.MeanUA)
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
