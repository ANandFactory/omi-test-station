package fct

import (
	_ "embed"
	"fmt"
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
		"mic_noisefloor": "Microphone", "mic_alive": "Microphone", "mic_hum": "Microphone",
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
