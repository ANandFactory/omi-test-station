package fct

import (
	_ "embed"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"omi-test-station/station"
)

//go:embed embed/merged.hex
var appHex []byte

//go:embed embed/merged_CPUNET.hex
var netHex []byte

type fctPhase struct {
	station.PhaseCtx
}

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
		FirmwareImages: map[string][]byte{
			"app": appHex,
			"net": netHex,
		},
		EmbeddedFiles: map[string][]byte{
			"firmware/merged.hex":        appHex,
			"firmware/merged_CPUNET.hex": netHex,
		},
	}
}

type fctState struct {
	ctx        *station.RunContext
	info       station.PhaseInfo
	rawLines   []string
	tonePlayer *station.AudioPlayer
}

func (p *fctPhase) Run(ctx *station.RunContext) error {
	info := p.Info()
	p.PhaseCtx.Init(ctx)
	p.PhaseName = info.Name

	st := &fctState{ctx: ctx, info: info}
	tree := st.buildTree()
	nr := station.Walk(tree, &p.PhaseCtx)

	if nr.Verdict == "FAIL" {
		for _, r := range p.Results {
			if r.Verdict == "FAIL" {
				return fmt.Errorf("%s: %s", r.TestID, r.Detail)
			}
		}
	}
	return nil
}

func (st *fctState) buildTree() *station.TestNode {
	return &station.TestNode{
		ID:   "fct",
		Name: "FCT",
		Setup: func(nc *station.PhaseCtx) error {
			st.ctx.DetectProbeIfNeeded()
			return nil
		},
		Children: []*station.TestNode{
			{
				ID:   "preflight",
				Name: "Preflight",
				Run: func(nc *station.PhaseCtx) {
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
				Run: func(nc *station.PhaseCtx) {
					if st.ctx.Identity != nil && st.ctx.Identity.Serial != "" {
						st.ctx.FlashOpts.PreResetUICR = station.UICRIdentityWrites(st.ctx.Identity.Serial, station.BoardRev)
					}
					results, err := st.ctx.Flash(st.info.FirmwareImages)
					for _, r := range results {
						nc.AddResult(r)
					}
					if err != nil {
						return
					}
				},
			},
			{
				ID:   "uart_resolve",
				Name: "UART Resolve",
				Run: func(nc *station.PhaseCtx) {
					r, err := st.ctx.ResolveUART()
					if r.TestID != "" {
						nc.AddResult(r)
					}
					if err != nil {
						nc.AddResult(station.SetupResult("uart", "FAIL", err.Error(), 0))
						return
					}
					waitForUARTShell(st.ctx, 10*time.Second)
				},
			},
			{
				ID:   "run_dir",
				Name: "Create Run Directory",
				Run: func(nc *station.PhaseCtx) {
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
				Setup: func(nc *station.PhaseCtx) error {
					station.SetSystemVolume(80)
					wav := generateToneWAV(1000, 30, 16000, 0.8)
					player, err := station.StartAudio(station.AudioPlayback{
						WAV:  wav,
						Name: "fct-tone.wav",
					})
					if err == nil {
						st.tonePlayer = player
					}
					time.Sleep(1 * time.Second)
					return nil
				},
				Teardown: func(nc *station.PhaseCtx) {
					if st.tonePlayer != nil {
						st.tonePlayer.Stop()
						st.tonePlayer = nil
					}
				},
				Run: func(nc *station.PhaseCtx) {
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
				Run: func(nc *station.PhaseCtx) {
					hwIDs := st.ctx.ReadHWIDs()
					if hwIDs.ChipUID != "" || hwIDs.Serial != "" {
						idFields := 0
						for _, v := range []string{hwIDs.ChipUID, hwIDs.Serial, hwIDs.BTAddr, hwIDs.ChipFamily, hwIDs.ChipVariant} {
							if v != "" {
								idFields++
							}
						}
						nc.AddResult(station.TeardownMeasured("hw_identity", "PASS",
							idFields, 1, 5, "fields",
							fmt.Sprintf("chip_uid=%s serial=%s bt=%s part=%s variant=%s",
								hwIDs.ChipUID, hwIDs.Serial, hwIDs.BTAddr, hwIDs.ChipFamily, hwIDs.ChipVariant), 0))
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
		"FCT > Setup",
		"FCT > SPI NOR Flash", "FCT > SD Card", "FCT > IMU Sensor", "FCT > Microphone",
		"FCT > Battery", "FCT > BLE Radio", "FCT > WiFi Radio", "FCT > Peripherals",
		"FCT > Teardown",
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

func waitForUARTShell(ctx *station.RunContext, maxWait time.Duration) {
	if ctx.UARTPort == "" {
		return
	}
	fmt.Printf("  Waiting for UART shell on %s...\n", ctx.UARTPort)
	t0 := time.Now()
	deadline := t0.Add(maxWait)
	for time.Now().Before(deadline) {
		if err := station.SendUARTCommand(ctx.UARTPort, ctx.Baud, "\r\n"); err == nil {
			fmt.Printf("  UART shell ready (%.1fs)\n", time.Since(t0).Seconds())
			return
		}
		time.Sleep(500 * time.Millisecond)
	}
	fmt.Printf("  UART shell not ready after %s\n", maxWait)
}
