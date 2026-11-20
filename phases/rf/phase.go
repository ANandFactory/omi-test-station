package rf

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

type rfPhase struct{}

func New() station.Phase { return &rfPhase{} }

func (p *rfPhase) Info() station.PhaseInfo {
	return station.PhaseInfo{
		ID:         "rf",
		Name:       "RF",
		FullName:   "RF Radio Validation",
		Stage:      "rf",
		Purpose:    "RF — BLE Radio Validation",
		BinaryName: "omi-rf",
		Capabilities: station.Capabilities{
			Programmer:    station.Required,
			DUTIdentifier: station.Required,
			UART:          station.Required,
			BLE:           station.Required,
		},
		AppHex: appHex,
		NetHex: netHex,
		EmbeddedFiles: map[string][]byte{
			"firmware/merged.hex":        appHex,
			"firmware/merged_CPUNET.hex": netHex,
		},
	}
}

func (p *rfPhase) Run(ctx *station.RunContext) (*station.PhaseResult, error) {
	info := p.Info()
	result := &station.PhaseResult{
		Meta:       map[string]string{},
		GroupOrder: []string{"Setup", "Verify", "BLE Radio", "Teardown"},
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
		Commands:  []string{"rf_test"},
		StartMark: "RF_TEST_START",
		EndPrefix: "RF_TEST_END",
	}
	rawLines, uartResults, meta, err := ctx.RunUARTTest(cfg)
	if err != nil {
		return result, fmt.Errorf("RF execution: %w", err)
	}
	if len(uartResults) == 0 {
		return result, fmt.Errorf("no test results received — check UART connection and firmware")
	}

	result.RawLines = rawLines
	result.Meta = meta
	result.Results = append(result.Results, uartResults...)

	os.WriteFile(filepath.Join(ctx.RunDir, "rf_raw.txt"), []byte(strings.Join(rawLines, "\n")), 0644)

	// Enable BLE advertising then run host BLE suite
	bleResults, err := p.runBLESuite(ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "  WARNING: BLE suite error: %v\n", err)
	}
	if len(bleResults) > 0 {
		result.Results = append(result.Results, bleResults...)
	}

	return result, nil
}

func (p *rfPhase) runBLESuite(ctx *station.RunContext) ([]station.TestResult, error) {
	fmt.Println("\nEnabling BLE advertising...")
	enableBLEAdvertising(ctx.UARTPort, ctx.Baud)

	if ctx.Instruments == nil || ctx.Instruments.BLE == nil {
		return nil, fmt.Errorf("BLE instrument required for RF suite")
	}

	fmt.Println("\n--- Host BLE Suite (throughput/PER/stability/bond) ---")

	cfg := station.BLEMfgSuiteConfig{
		BLE:          ctx.Instruments.BLE,
		UARTPort:     ctx.UARTPort,
		Baud:         ctx.Baud,
		BurstBytes:   20000,
		PERPackets:   1000,
		PERPktSize:   100,
		StabilityDur: 120,
		SkipBond:     false,
	}

	return station.RunBLEMfgSuite(cfg)
}

func enableBLEAdvertising(port string, baud int) {
	if port == "" {
		return
	}
	station.SendUARTCommand(port, baud, "ble on")
}

func (p *rfPhase) Doctor() {
}
