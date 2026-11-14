package fct

import (
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"strings"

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
		AppHex:     appHex,
		NetHex:     netHex,
	}
}

func (p *fctPhase) Run(ctx *station.RunContext) (*station.PhaseResult, error) {
	info := p.Info()
	result := &station.PhaseResult{
		Meta:       map[string]string{},
		GroupOrder: groupOrder(),
	}

	ctx.DetectJLinkIfNeeded()

	preflight, err := ctx.Preflight()
	result.Results = append(result.Results, preflight)
	if err != nil {
		return result, err
	}

	flash, err := ctx.Flash(info.AppHex, info.NetHex)
	result.Results = append(result.Results, flash)
	if err != nil {
		return result, err
	}

	uartSetup, err := ctx.ResolveUART()
	if uartSetup.TestID != "" {
		result.Results = append(result.Results, uartSetup)
	}
	if err != nil {
		return result, err
	}

	if err := ctx.CreateRunDir(info.ID); err != nil {
		return result, fmt.Errorf("create run dir: %w", err)
	}
	ctx.PrintHeader(info.Name, info.FullName)

	cfg := station.UARTConfig{
		Commands:   []string{"autotest"},
		StartMark:  "FCT_START",
		EndPrefix:  "FCT_END",
		MetaPrefix: "FCT_META",
	}
	rawLines, uartResults, meta, err := ctx.RunUARTTest(cfg)
	if err != nil {
		return result, fmt.Errorf("FCT execution: %w", err)
	}
	if len(uartResults) == 0 {
		return result, fmt.Errorf("no test results received — check UART connection and firmware")
	}

	result.RawLines = rawLines
	result.Meta = meta
	assignGroups(uartResults)
	result.Results = append(result.Results, uartResults...)

	os.WriteFile(filepath.Join(ctx.RunDir, "fct_raw.txt"), []byte(strings.Join(rawLines, "\n")), 0644)

	hwIDs := ctx.ReadHWIDs()
	if hwIDs.ChipUID != "" || hwIDs.Serial != "" {
		idFields := 0
		for _, v := range []string{hwIDs.ChipUID, hwIDs.Serial, hwIDs.BTAddr, hwIDs.FICRPart, hwIDs.FICRVariant} {
			if v != "" {
				idFields++
			}
		}
		result.Results = append(result.Results, station.TeardownMeasured("hw_identity", "PASS",
			idFields, 1, 5, "fields",
			fmt.Sprintf("chip_uid=%s serial=%s bt=%s part=%s variant=%s",
				hwIDs.ChipUID, hwIDs.Serial, hwIDs.BTAddr, hwIDs.FICRPart, hwIDs.FICRVariant), 0))
	}

	return result, nil
}

func (p *fctPhase) Doctor() {
	// No extra checks beyond station-level doctor
}

func groupOrder() []string {
	return []string{
		"Setup", "Verify",
		"SPI NOR Flash", "SD Card", "IMU Sensor", "Microphone",
		"Battery", "BLE Radio", "WiFi Radio", "Peripherals", "BOM",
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

// Phase returns the legacy PhaseDefinition for backward compatibility.
func Phase() station.PhaseDefinition {
	return station.PhaseDefinition{
		Config: station.PhaseConfig{
			ID:         "fct",
			Name:       "FCT",
			FullName:   "Functional Component Test",
			Stage:      "fct",
			Commands:   []string{"autotest"},
			StartMark:  "FCT_START",
			EndPrefix:  "FCT_END",
			MetaPrefix: "FCT_META",
			Purpose:    "FCT — Functional Component Tests",
			BinaryName: "omi-fct",
		},
		AppHex: appHex,
		NetHex: netHex,
	}
}
