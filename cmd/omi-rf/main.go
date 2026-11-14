package main

import (
	"bufio"
	"embed"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"go.bug.st/serial"
	"omi-test-station/station"
)

//go:embed embed/merged.hex
var appHex []byte

//go:embed embed/merged_CPUNET.hex
var netHex []byte

//go:embed embed/scripts
var scriptsFS embed.FS

func main() {
	station.Run(station.PhaseConfig{
		ID:         "rf",
		Name:       "RF",
		FullName:   "RF Radio Validation",
		Stage:      "rf",
		Commands:   []string{"rf_test"},
		StartMark:  "RF_TEST_START",
		EndPrefix:  "RF_TEST_END",
		MetaPrefix: "",
		Purpose:    "RF — BLE Radio Validation",
		BinaryName: "omi-rf",
		Hooks: station.PhaseHooks{
			PostTest:      rfPostTest,
			ScriptsFS:     &scriptsFS,
			ScriptsPrefix: "embed/scripts",
			Doctor:        checkPython,
		},
	}, appHex, netHex)
}

func rfPostTest(ctx *station.RunContext) ([]station.TestResult, error) {
	fmt.Println("\nEnabling BLE advertising...")
	if ctx.UARTPort != "" {
		mode := &serial.Mode{BaudRate: ctx.Baud}
		ser, err := serial.Open(ctx.UARTPort, mode)
		if err == nil {
			ser.SetReadTimeout(2 * time.Second)
			ser.Write([]byte("ble on\r\n"))
			time.Sleep(2 * time.Second)
			buf := make([]byte, 4096)
			ser.Read(buf)
			ser.Close()
		}
	}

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

	var results []station.TestResult

	if tp, ok := wats["throughput"].(map[string]interface{}); ok {
		readKbps, _ := tp["read_kbps"].(float64)
		writeKbps, _ := tp["write_kbps"].(float64)
		results = append(results, station.TestResult{
			TestID:     "ble_throughput",
			Verdict:    strVal(tp["verdict"]),
			Measured:   readKbps,
			LowerLimit: 50,
			UpperLimit: "",
			Comparator: "GTE",
			Units:      "kbps",
			Detail:     fmt.Sprintf("read=%.1f write=%.1f kbps", readKbps, writeKbps),
			Group:      "BLE Radio",
		})
	}

	if per, ok := wats["per"].(map[string]interface{}); ok {
		perPct, _ := per["per_pct"].(float64)
		sent, _ := per["sent"].(float64)
		received, _ := per["received"].(float64)
		results = append(results, station.TestResult{
			TestID:     "ble_per",
			Verdict:    strVal(per["verdict"]),
			Measured:   perPct,
			LowerLimit: "",
			UpperLimit: 1.0,
			Comparator: "LTE",
			Units:      "%",
			Detail:     fmt.Sprintf("%.0f/%.0f packets", received, sent),
			Group:      "BLE Radio",
		})
	}

	if stab, ok := wats["stability"].(map[string]interface{}); ok {
		durS, _ := stab["duration_s"].(float64)
		successPct, _ := stab["success_pct"].(float64)
		results = append(results, station.TestResult{
			TestID:     "ble_stability",
			Verdict:    strVal(stab["verdict"]),
			Measured:   durS,
			LowerLimit: stab["target_s"],
			UpperLimit: "",
			Comparator: "GTE",
			Units:      "s",
			Detail:     fmt.Sprintf("%.1fs, %.1f%% writes OK", durS, successPct),
			Group:      "BLE Radio",
		})
	}

	if bond, ok := wats["bond_pair"].(map[string]interface{}); ok {
		results = append(results, station.TestResult{
			TestID:     "ble_bond",
			Verdict:    strVal(bond["verdict"]),
			Comparator: "BOOL",
			Detail:     "connect > pair > verify > disconnect > reconnect > verify > unbond",
			Group:      "BLE Radio",
		})
	}

	fmt.Printf("  BLE suite: %d tests\n", len(results))
	return results, nil
}

func strVal(v interface{}) string {
	if s, ok := v.(string); ok {
		return s
	}
	return "UNKNOWN"
}

// parseResultLine and parseNumOrString kept for UART result parsing compatibility
func parseResultLine(line string) (station.TestResult, bool) {
	parts := strings.Split(line, "|")
	if len(parts) < 8 || parts[0] != "RESULT" {
		return station.TestResult{}, false
	}

	verdictMap := map[string]string{"P": "PASS", "F": "FAIL", "S": "SKIP"}
	verdict := parts[2]
	if v, ok := verdictMap[verdict]; ok {
		verdict = v
	}

	r := station.TestResult{
		TestID:  parts[1],
		Verdict: verdict,
		Units:   parts[6],
	}

	r.Measured = parseNumOrString(parts[3])
	r.LowerLimit = parseNumOrString(parts[4])
	r.UpperLimit = parseNumOrString(parts[5])
	r.Comparator = station.InferComparator(r.Measured, r.LowerLimit, r.UpperLimit)

	if d, err := strconv.Atoi(parts[7]); err == nil {
		r.DurationMs = d
	}

	if len(parts) > 8 {
		r.Detail = strings.Join(parts[8:], "|")
	}

	return r, true
}

func parseNumOrString(s string) any {
	if s == "" {
		return s
	}
	if n, err := strconv.Atoi(s); err == nil {
		return n
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		return f
	}
	return s
}

func checkPython() {
	out, err := exec.Command("python3", "-c", "import bleak; print('bleak', bleak.__version__)").CombinedOutput()
	if err != nil {
		fmt.Println("  [WARN] python3 bleak not installed (pip install bleak)")
	} else {
		fmt.Printf("  [OK] %s\n", strings.TrimSpace(string(out)))
	}
}

// Unused import guards
var (
	_ = bufio.NewReader
	_ = serial.Mode{}
)
