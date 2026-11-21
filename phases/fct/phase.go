package fct

import (
	_ "embed"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"omi-test-station/station"
)

//go:embed embed/merged.hex
var appHex []byte

//go:embed embed/merged_CPUNET.hex
var netHex []byte

type fctPhase struct{}

func New() station.Phase { return &fctPhase{} }

func (p *fctPhase) Info() station.PhaseInfo {
	return station.PhaseInfo{
		ID:         "fct",
		Name:       "FCT",
		FullName:   "Functional Component Test",
		Stage:      "fct",
		Purpose:    "FCT — Functional Component Tests",
		BinaryName: "omi-fct",
		Capabilities: station.Capabilities{
			Programmer:    station.Required,
			DUTIdentifier: station.Required,
			UART:          station.Required,
		},
		AppHex: appHex,
		NetHex: netHex,
		EmbeddedFiles: map[string][]byte{
			"firmware/merged.hex":        appHex,
			"firmware/merged_CPUNET.hex": netHex,
		},
	}
}

type fctState struct {
	ctx      *station.RunContext
	info     station.PhaseInfo
	rawLines []string
}

func (p *fctPhase) Run(ctx *station.RunContext) (*station.PhaseResult, error) {
	info := p.Info()
	st := &fctState{ctx: ctx, info: info}

	tree := st.buildTree()
	nc := station.NewNodeCtx(ctx)
	nr := station.Walk(tree, nc)

	var runErr error
	if nr.Verdict == "FAIL" {
		for _, r := range nc.Results {
			if r.Verdict == "FAIL" {
				runErr = fmt.Errorf("%s: %s", r.TestID, r.Detail)
				break
			}
		}
	}

	return &station.PhaseResult{
		Results:    nc.Results,
		RawLines:   st.rawLines,
		Meta:       nc.Meta,
		GroupOrder: groupOrder(),
	}, runErr
}

func (st *fctState) buildTree() *station.TestNode {
	return &station.TestNode{
		ID:   "fct",
		Name: "FCT",
		Setup: func(nc *station.NodeCtx) error {
			st.ctx.DetectJLinkIfNeeded()
			return nil
		},
		Children: []*station.TestNode{
			{
				ID:   "preflight",
				Name: "Preflight",
				Run: func(nc *station.NodeCtx) {
					r, err := st.ctx.Preflight()
					nc.AddResult(r)
					if err != nil {
						return
					}
				},
			},
			{
				ID:   "flash",
				Name: "Flash",
				Run: func(nc *station.NodeCtx) {
					r, err := st.ctx.Flash(st.info.AppHex, st.info.NetHex)
					nc.AddResult(r)
					if err != nil {
						return
					}
				},
			},
			{
				ID:   "uart_resolve",
				Name: "UART Resolve",
				Run: func(nc *station.NodeCtx) {
					r, err := st.ctx.ResolveUART()
					if r.TestID != "" {
						nc.AddResult(r)
					}
					if err != nil {
						nc.AddResult(station.SetupResult("uart", "FAIL", err.Error(), 0))
						return
					}
					st.ctx.WaitForUARTShell(10 * time.Second)
				},
			},
			{
				ID:   "run_dir",
				Name: "Create Run Directory",
				Run: func(nc *station.NodeCtx) {
					if err := st.ctx.CreateRunDir(st.info.ID); err != nil {
						nc.AddResult(station.SetupResult("run_dir", "FAIL", err.Error(), 0))
						return
					}
					nc.RunDir = st.ctx.RunDir
					st.ctx.PrintHeader(st.info.Name, st.info.FullName)
				},
			},
			{
				ID:   "uart_test",
				Name: "UART Autotest",
				Setup: func(nc *station.NodeCtx) error {
					// Play a 1kHz tone so the T5838 mic AAD wakes up and
					// the mic_rms test sees signal above the noise floor.
					exec.Command("osascript", "-e", "set volume output volume 80").Run()
					wav := generateToneWAV(1000, 30, 16000, 0.8)
					tmp, err := os.CreateTemp("", "fct-tone-*.wav")
					if err != nil {
						return nil
					}
					tmp.Write(wav)
					tmp.Close()
					cmd := exec.Command("afplay", tmp.Name())
					if err := cmd.Start(); err == nil {
						nc.Meta["_fct_tone_pid"] = fmt.Sprintf("%d", cmd.Process.Pid)
						nc.Meta["_fct_tone_file"] = tmp.Name()
					} else {
						os.Remove(tmp.Name())
					}
					time.Sleep(1 * time.Second)
					return nil
				},
				Teardown: func(nc *station.NodeCtx) {
					if pidStr, ok := nc.Meta["_fct_tone_pid"]; ok {
						pid := 0
						fmt.Sscanf(pidStr, "%d", &pid)
						if pid > 0 {
							if p, err := os.FindProcess(pid); err == nil {
								p.Kill()
							}
						}
					}
					if f, ok := nc.Meta["_fct_tone_file"]; ok {
						os.Remove(f)
					}
				},
				Run: func(nc *station.NodeCtx) {
					cfg := station.UARTConfig{
						Commands:   []string{"autotest"},
						StartMark:  "FCT_START",
						EndPrefix:  "FCT_END",
						MetaPrefix: "FCT_META",
					}
					rawLines, uartResults, meta, err := st.ctx.RunUARTTest(cfg)
					if err != nil {
						nc.AddResult(station.TestResult{
							TestID: "uart_test", Verdict: "FAIL",
							Detail: fmt.Sprintf("FCT execution: %v", err),
						})
						return
					}
					if len(uartResults) == 0 {
						nc.AddResult(station.TestResult{
							TestID: "uart_test", Verdict: "FAIL",
							Detail: "no test results received — check UART connection and firmware",
						})
						return
					}

					st.rawLines = rawLines
					for k, v := range meta {
						nc.Meta[k] = v
					}
					assignGroups(uartResults)
					for _, r := range uartResults {
						nc.AddResult(r)
					}

					if st.ctx.RunDir != "" {
						os.WriteFile(filepath.Join(st.ctx.RunDir, "fct_raw.txt"), []byte(strings.Join(rawLines, "\n")), 0644)
					}
				},
			},
			{
				ID:   "hw_identity",
				Name: "HW Identity",
				Run: func(nc *station.NodeCtx) {
					hwIDs := st.ctx.ReadHWIDs()
					if hwIDs.ChipUID != "" || hwIDs.Serial != "" {
						idFields := 0
						for _, v := range []string{hwIDs.ChipUID, hwIDs.Serial, hwIDs.BTAddr, hwIDs.FICRPart, hwIDs.FICRVariant} {
							if v != "" {
								idFields++
							}
						}
						nc.AddResult(station.TeardownMeasured("hw_identity", "PASS",
							idFields, 1, 5, "fields",
							fmt.Sprintf("chip_uid=%s serial=%s bt=%s part=%s variant=%s",
								hwIDs.ChipUID, hwIDs.Serial, hwIDs.BTAddr, hwIDs.FICRPart, hwIDs.FICRVariant), 0))
					}
				},
			},
		},
	}
}

func (p *fctPhase) Doctor() {
	// No extra checks beyond station-level doctor
}

func groupOrder() []string {
	return []string{
		"Setup",
		"SPI NOR Flash", "SD Card", "IMU Sensor", "Microphone",
		"Battery", "BLE Radio", "WiFi Radio", "Peripherals",
		"Teardown",
	}
}

func assignGroups(results []station.TestResult) {
	idMap := map[string]string{
		"flash_id": "SPI NOR Flash", "flash_rw": "SPI NOR Flash", "flash_write_speed": "SPI NOR Flash", "flash_read_speed": "SPI NOR Flash",
		"sd_detect": "SD Card", "sd_rw": "SD Card", "sd_write_speed": "SD Card", "sd_read_speed": "SD Card",
		"imu_id": "IMU Sensor", "imu_accel": "IMU Sensor",
		"mic_noisefloor": "Microphone", "mic_alive": "Microphone", "mic_hum": "Microphone", "mic2_rms": "Microphone",
		"battery_v": "Battery", "battery_chg": "Battery",
		"ble_addr": "BLE Radio", "ble_scan": "BLE Radio", "ble_throughput": "BLE Radio",
		"ble_per": "BLE Radio", "ble_stability": "BLE Radio", "ble_bond": "BLE Radio",
		"ble_phy": "BLE Radio", "rfsw": "BLE Radio",
		"wifi_scan": "WiFi Radio", "wifi_ssid": "WiFi Radio",
		"led_rgb": "Peripherals", "motor_vib": "Peripherals", "button": "Peripherals",
		"bom_mcu": "BOM", "bom_wifi_mac": "BOM",
	}
	prefixMap := map[string]string{
		"flash": "SPI NOR Flash", "sd": "SD Card", "imu": "IMU Sensor",
		"mic": "Microphone", "battery": "Battery", "ble": "BLE Radio",
		"rfsw": "BLE Radio", "wifi": "WiFi Radio",
		"led": "Peripherals", "motor": "Peripherals", "button": "Peripherals",
		"bom": "BOM",
	}
	for i := range results {
		if results[i].Group != "" {
			continue
		}
		if g, ok := idMap[results[i].TestID]; ok {
			results[i].Group = g
			continue
		}
		prefix := strings.Split(results[i].TestID, "_")[0]
		if g, ok := prefixMap[prefix]; ok {
			results[i].Group = g
		}
	}
}

func generateToneWAV(freqHz, durationSec, sampleRate int, amplitude float64) []byte {
	numSamples := sampleRate * durationSec
	dataSize := numSamples * 2
	buf := make([]byte, 44+dataSize)

	copy(buf[0:4], "RIFF")
	binary.LittleEndian.PutUint32(buf[4:8], uint32(36+dataSize))
	copy(buf[8:12], "WAVE")
	copy(buf[12:16], "fmt ")
	binary.LittleEndian.PutUint32(buf[16:20], 16)
	binary.LittleEndian.PutUint16(buf[20:22], 1)
	binary.LittleEndian.PutUint16(buf[22:24], 1)
	binary.LittleEndian.PutUint32(buf[24:28], uint32(sampleRate))
	binary.LittleEndian.PutUint32(buf[28:32], uint32(sampleRate*2))
	binary.LittleEndian.PutUint16(buf[32:34], 2)
	binary.LittleEndian.PutUint16(buf[34:36], 16)
	copy(buf[36:40], "data")
	binary.LittleEndian.PutUint32(buf[40:44], uint32(dataSize))

	for i := 0; i < numSamples; i++ {
		sample := int16(amplitude * 32767.0 * math.Sin(2.0*math.Pi*float64(freqHz)*float64(i)/float64(sampleRate)))
		binary.LittleEndian.PutUint16(buf[44+i*2:46+i*2], uint16(sample))
	}
	return buf
}
