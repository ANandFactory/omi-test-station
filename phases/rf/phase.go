package rf

import (
	"embed"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"omi-test-station/station"
)

//go:embed embed/merged.hex
var appHex []byte

//go:embed embed/merged_CPUNET.hex
var netHex []byte

//go:embed embed/scripts
var scriptsFS embed.FS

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
		AppHex:     appHex,
		NetHex:     netHex,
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

	scriptsDir, cleanup, err := ctx.ExtractScripts(scriptsFS, "embed/scripts")
	if err != nil {
		return nil, fmt.Errorf("extract scripts: %w", err)
	}
	defer cleanup()

	fmt.Println("\n--- Host BLE Suite (throughput/PER/stability/bond) ---")

	suitePath := filepath.Join(scriptsDir, "ble_mfg_suite.py")
	if _, err := os.Stat(suitePath); err != nil {
		return nil, fmt.Errorf("ble_mfg_suite.py not found in %s", scriptsDir)
	}

	jsonFile := filepath.Join(ctx.RunDir, "ble_mfg_suite.json")
	htmlFile := filepath.Join(ctx.RunDir, "ble_mfg_suite.html")

	args := []string{
		"-I", suitePath,
		"--uart", ctx.UARTPort,
		"--name", "Omi FCT",
		"--packets", "1000",
		"--duration", "120",
		"--bond-cycles", "1",
		"--json-file", jsonFile,
		"--output", htmlFile,
		"--json",
	}

	cmd := exec.Command("python3", args...)
	cmd.Dir = scriptsDir
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	exitCode := 0
	if err := cmd.Run(); err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			exitCode = exitErr.ExitCode()
		} else {
			return nil, fmt.Errorf("run ble_mfg_suite.py: %w", err)
		}
	}

	data, err := os.ReadFile(jsonFile)
	if err != nil {
		return nil, fmt.Errorf("read BLE suite JSON: %w (exit=%d)", err, exitCode)
	}

	var wats map[string]interface{}
	if err := json.Unmarshal(data, &wats); err != nil {
		return nil, fmt.Errorf("parse BLE suite JSON: %w", err)
	}

	return parseBLESuiteResults(wats), nil
}

func enableBLEAdvertising(port string, baud int) {
	if port == "" {
		return
	}
	if runtime.GOOS == "darwin" {
		pyScript := fmt.Sprintf(`
import serial, time
s = serial.Serial(%q, %d, timeout=5)
time.sleep(0.5)
s.read(s.in_waiting)
s.write(b'ble on\r\n')
time.sleep(2)
s.read(s.in_waiting)
s.close()
`, port, baud)
		exec.Command("python3", "-I", "-c", pyScript).Run()
	}
}

func parseBLESuiteResults(wats map[string]interface{}) []station.TestResult {
	var results []station.TestResult

	if tp, ok := wats["throughput"].(map[string]interface{}); ok {
		readKbps, _ := tp["read_kbps"].(float64)
		writeKbps, _ := tp["write_kbps"].(float64)
		results = append(results, station.TestResult{
			TestID: "ble_throughput", Verdict: strVal(tp["verdict"]),
			Measured: readKbps, LowerLimit: 50, UpperLimit: "",
			Comparator: "GTE", Units: "kbps",
			Detail: fmt.Sprintf("read=%.1f write=%.1f kbps", readKbps, writeKbps),
			Group: "BLE Radio",
		})
	}

	if per, ok := wats["per"].(map[string]interface{}); ok {
		perPct, _ := per["per_pct"].(float64)
		sent, _ := per["sent"].(float64)
		received, _ := per["received"].(float64)
		results = append(results, station.TestResult{
			TestID: "ble_per", Verdict: strVal(per["verdict"]),
			Measured: perPct, LowerLimit: "", UpperLimit: 1.0,
			Comparator: "LTE", Units: "%",
			Detail: fmt.Sprintf("%.0f/%.0f packets", received, sent),
			Group: "BLE Radio",
		})
	}

	if stab, ok := wats["stability"].(map[string]interface{}); ok {
		durS, _ := stab["duration_s"].(float64)
		successPct, _ := stab["success_pct"].(float64)
		results = append(results, station.TestResult{
			TestID: "ble_stability", Verdict: strVal(stab["verdict"]),
			Measured: durS, LowerLimit: stab["target_s"], UpperLimit: "",
			Comparator: "GTE", Units: "s",
			Detail: fmt.Sprintf("%.1fs, %.1f%% writes OK", durS, successPct),
			Group: "BLE Radio",
		})
	}

	if bond, ok := wats["bond_pair"].(map[string]interface{}); ok {
		results = append(results, station.TestResult{
			TestID: "ble_bond", Verdict: strVal(bond["verdict"]),
			Comparator: "BOOL",
			Detail: "connect > pair > verify > disconnect > reconnect > verify > unbond",
			Group: "BLE Radio",
		})
	}

	fmt.Printf("  BLE suite: %d tests\n", len(results))
	return results
}

func strVal(v interface{}) string {
	if s, ok := v.(string); ok {
		return s
	}
	return "UNKNOWN"
}

func (p *rfPhase) Doctor() {
	station.CmdDoctor()
	out, err := exec.Command("python3", "-c", "import bleak; print('bleak', bleak.__version__)").CombinedOutput()
	if err != nil {
		fmt.Println("  [WARN] python3 bleak not installed (pip install bleak)")
	} else {
		fmt.Printf("  [OK] %s\n", strings.TrimSpace(string(out)))
	}
}

// Phase returns the legacy PhaseDefinition for backward compatibility.
func Phase() station.PhaseDefinition {
	return station.PhaseDefinition{
		Config: station.PhaseConfig{
			ID:         "rf",
			Name:       "RF",
			FullName:   "RF Radio Validation",
			Stage:      "rf",
			Commands:   []string{"rf_test"},
			StartMark:  "RF_TEST_START",
			EndPrefix:  "RF_TEST_END",
			Purpose:    "RF — BLE Radio Validation",
			BinaryName: "omi-rf",
			Hooks: station.PhaseHooks{
				PostTest:      rfPostTest,
				ScriptsFS:     &scriptsFS,
				ScriptsPrefix: "embed/scripts",
				Doctor:        checkDeps,
			},
		},
		AppHex: appHex,
		NetHex: netHex,
	}
}

func rfPostTest(ctx *station.RunContext) ([]station.TestResult, error) {
	fmt.Println("\nEnabling BLE advertising...")
	enableBLEAdvertising(ctx.UARTPort, ctx.Baud)

	if ctx.ScriptsDir == "" {
		return nil, fmt.Errorf("no scripts directory — BLE suite requires embedded scripts")
	}

	fmt.Println("\n--- Host BLE Suite (throughput/PER/stability/bond) ---")

	suitePath := filepath.Join(ctx.ScriptsDir, "ble_mfg_suite.py")
	if _, err := os.Stat(suitePath); err != nil {
		return nil, fmt.Errorf("ble_mfg_suite.py not found in %s", ctx.ScriptsDir)
	}

	jsonFile := filepath.Join(ctx.RunDir, "ble_mfg_suite.json")
	htmlFile := filepath.Join(ctx.RunDir, "ble_mfg_suite.html")

	args := []string{
		"-I", suitePath,
		"--uart", ctx.UARTPort,
		"--name", "Omi FCT",
		"--packets", "1000",
		"--duration", "120",
		"--bond-cycles", "1",
		"--json-file", jsonFile,
		"--output", htmlFile,
		"--json",
	}

	cmd := exec.Command("python3", args...)
	cmd.Dir = ctx.ScriptsDir
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	exitCode := 0
	if err := cmd.Run(); err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			exitCode = exitErr.ExitCode()
		} else {
			return nil, fmt.Errorf("run ble_mfg_suite.py: %w", err)
		}
	}

	data, err := os.ReadFile(jsonFile)
	if err != nil {
		return nil, fmt.Errorf("read BLE suite JSON: %w (exit=%d)", err, exitCode)
	}

	var wats map[string]interface{}
	if err := json.Unmarshal(data, &wats); err != nil {
		return nil, fmt.Errorf("parse BLE suite JSON: %w", err)
	}

	return parseBLESuiteResults(wats), nil
}

func checkDeps() {
	out, err := exec.Command("python3", "-c", "import bleak; print('bleak', bleak.__version__)").CombinedOutput()
	if err != nil {
		fmt.Println("  [WARN] python3 bleak not installed (pip install bleak)")
	} else {
		fmt.Printf("  [OK] %s\n", strings.TrimSpace(string(out)))
	}
}
