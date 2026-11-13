package main

import (
	"bufio"
	"embed"
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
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

var phase = station.PhaseConfig{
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
}

func main() {
	station.Init(phase, appHex, netHex)

	if len(os.Args) < 2 {
		printUsage()
		os.Exit(2)
	}

	cmd := os.Args[1]
	args := os.Args[2:]

	switch cmd {
	case "flash":
		if err := station.CmdFlash(args); err != nil {
			fmt.Fprintf(os.Stderr, "flash: %v\n", err)
			os.Exit(1)
		}
	case "run":
		if err := cmdRun(args); err != nil {
			fmt.Fprintf(os.Stderr, "run: %v\n", err)
			os.Exit(1)
		}
	case "all":
		if err := cmdAll(args); err != nil {
			fmt.Fprintf(os.Stderr, "all: %v\n", err)
			os.Exit(1)
		}
	case "upload":
		if err := station.CmdUpload(args); err != nil {
			fmt.Fprintf(os.Stderr, "upload: %v\n", err)
			os.Exit(1)
		}
	case "dump":
		if err := station.CmdDump(args); err != nil {
			fmt.Fprintf(os.Stderr, "dump: %v\n", err)
			os.Exit(1)
		}
	case "patch":
		if err := station.CmdPatch(args); err != nil {
			fmt.Fprintf(os.Stderr, "patch: %v\n", err)
			os.Exit(1)
		}
	case "releases":
		if err := station.CmdReleases(args); err != nil {
			fmt.Fprintf(os.Stderr, "releases: %v\n", err)
			os.Exit(1)
		}
	case "ports":
		if err := station.CmdPorts(); err != nil {
			fmt.Fprintf(os.Stderr, "ports: %v\n", err)
			os.Exit(1)
		}
	case "describe":
		station.CmdDescribe()
	case "doctor":
		station.CmdDoctor()
		checkPython()
	case "info":
		station.PrintInfo()
	case "version":
		fmt.Printf("Program:  %s\n", station.ProgramVersionString())
		fmt.Printf("Station:  %s\n", station.StationVersionString())
		fmt.Printf("Firmware: %s\n", station.FwVersionString())
	case "help", "-h", "--help":
		printUsage()
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n\n", cmd)
		printUsage()
		os.Exit(2)
	}
}

func printUsage() {
	fmt.Println("omi-rf — RF Radio Validation (UART + BLE host suite)")
	fmt.Println()
	fmt.Println("Commands:")
	fmt.Println("  flash    Flash RF test firmware")
	fmt.Println("  run      Run UART rf_test + host BLE suite (throughput/PER/stability/bond)")
	fmt.Println("  all      Flash + Run + Encrypt + Upload")
	fmt.Println("  upload   Upload encrypted results")
	fmt.Println("  dump     Download firmware from platform")
	fmt.Println("  patch    Manage patches")
	fmt.Println("  releases List releases")
	fmt.Println("  ports    Show serial ports")
	fmt.Println("  doctor   Check prerequisites")
	fmt.Println("  info     Show station info")
	fmt.Println("  version  Show version")
}

func checkPython() {
	out, err := exec.Command("python3", "-c", "import bleak; print('bleak', bleak.__version__)").CombinedOutput()
	if err != nil {
		fmt.Println("  [WARN] python3 bleak not installed (pip install bleak)")
	} else {
		fmt.Printf("  [OK] %s\n", strings.TrimSpace(string(out)))
	}
}

func extractScripts() (string, error) {
	tmpDir, err := os.MkdirTemp("", "omi-rf-scripts-*")
	if err != nil {
		return "", err
	}
	err = fs.WalkDir(scriptsFS, "embed/scripts", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel("embed/scripts", path)
		dest := filepath.Join(tmpDir, rel)
		if d.IsDir() {
			return os.MkdirAll(dest, 0755)
		}
		if d.Name() == ".gitkeep" {
			return nil
		}
		data, err := scriptsFS.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(dest, data, 0644)
	})
	return tmpDir, err
}

// runUARTTests sends rf_test over UART and collects RESULT| lines.
func runUARTTests(port string, baud, timeoutSecs int) ([]station.TestResult, map[string]string, error) {
	mode := &serial.Mode{BaudRate: baud}
	ser, err := serial.Open(port, mode)
	if err != nil {
		return nil, nil, fmt.Errorf("open %s: %w", port, err)
	}
	defer ser.Close()

	ser.SetReadTimeout(2 * time.Second)

	buf := make([]byte, 4096)
	ser.Read(buf)
	ser.Write([]byte("\r\n"))
	time.Sleep(500 * time.Millisecond)
	ser.Read(buf)

	fmt.Println("Sending: rf_test")
	ser.Write([]byte("rf_test\r\n"))

	var results []station.TestResult
	meta := map[string]string{}
	started := false
	deadline := time.Now().Add(time.Duration(timeoutSecs) * time.Second)
	lastResultTime := time.Now()

	reader := bufio.NewReader(ser)
	for time.Now().Before(deadline) {
		line, err := reader.ReadString('\n')
		if err != nil {
			if started && time.Since(lastResultTime) > 15*time.Second {
				break
			}
			continue
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}

		if line == "RF_TEST_START" {
			started = true
			continue
		}

		if strings.HasPrefix(line, "RESULT|") {
			if r, ok := parseResultLine(line); ok {
				results = append(results, r)
				lastResultTime = time.Now()
				fmt.Printf("  [%s] %s\n", shortVerdict(r.Verdict), r.TestID)
			}
		}

		if strings.HasPrefix(line, "RF_TEST_END") {
			break
		}
	}

	// Send ble on so device starts advertising for the BLE suite
	fmt.Println("\nEnabling BLE advertising...")
	ser.Write([]byte("ble on\r\n"))
	time.Sleep(2 * time.Second)
	ser.Read(buf)

	return results, meta, nil
}

func shortVerdict(v string) string {
	switch v {
	case "PASS":
		return "P"
	case "FAIL":
		return "F"
	case "SKIP":
		return "S"
	}
	return "?"
}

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

// runBLESuite runs the host-side BLE mfg suite via Python.
func runBLESuite(scriptsDir, uartPort, runDir, bleName string, packets, duration, bondCycles int) ([]station.TestResult, error) {
	suitePath := filepath.Join(scriptsDir, "ble_mfg_suite.py")
	if _, err := os.Stat(suitePath); err != nil {
		return nil, fmt.Errorf("ble_mfg_suite.py not found in %s", scriptsDir)
	}

	jsonFile := filepath.Join(runDir, "ble_mfg_suite.json")
	htmlFile := filepath.Join(runDir, "ble_mfg_suite.html")

	args := []string{
		"-I", suitePath,
		"--uart", uartPort,
		"--name", bleName,
		"--packets", fmt.Sprintf("%d", packets),
		"--duration", fmt.Sprintf("%d", duration),
		"--bond-cycles", fmt.Sprintf("%d", bondCycles),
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

	// Parse the WATS JSON file and convert to TestResult format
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
		})
	}

	if bond, ok := wats["bond_pair"].(map[string]interface{}); ok {
		results = append(results, station.TestResult{
			TestID:     "ble_bond",
			Verdict:    strVal(bond["verdict"]),
			Comparator: "BOOL",
			Detail:     "connect > pair > verify > disconnect > reconnect > verify > unbond",
		})
	}

	return results, nil
}

func strVal(v interface{}) string {
	if s, ok := v.(string); ok {
		return s
	}
	return "UNKNOWN"
}

func cmdRun(args []string) error {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	uart := fs.String("uart", "", "UART device path")
	jlink := fs.String("jlink", "", "J-Link serial number")
	baud := fs.Int("baud", 230400, "UART baud rate")
	dutID := fs.String("dut-id", "DUT001", "Device under test ID")
	board := fs.String("board", "Omi CV1", "Board name")
	outputDir := fs.String("output", "runs", "Output directory")
	timeout := fs.Int("timeout", 120, "UART test timeout in seconds")
	noEncrypt := fs.Bool("no-encrypt", false, "Skip encryption")
	bleName := fs.String("ble-name", "Omi FCT", "BLE device name for host suite")
	blePackets := fs.Int("ble-packets", 1000, "PER packet count")
	bleDuration := fs.Int("ble-duration", 120, "Stability soak duration (seconds)")
	bleBondCycles := fs.Int("ble-bond-cycles", 1, "Bond/pair test cycles")
	skipBLE := fs.Bool("skip-ble", false, "Skip host-side BLE suite")
	fs.Parse(args)

	var setupResults []station.TestResult

	if err := station.ValidateStation(); err != nil {
		return err
	}

	jlinkSerial := *jlink
	if jlinkSerial == "" {
		if detected, err := station.DetectJLink(); err == nil && detected != "" {
			jlinkSerial = detected
		}
	}

	t0uart := time.Now()
	port := *uart
	if port == "" && jlinkSerial != "" {
		resolved, err := station.ResolveJLinkUART(jlinkSerial)
		if err != nil {
			return fmt.Errorf("J-Link %s UART resolution: %w", jlinkSerial, err)
		}
		port = resolved
		fmt.Printf("J-Link %s → UART: %s\n", jlinkSerial, port)
	}
	if port == "" {
		detected, err := station.AutoDetectUART()
		if err != nil {
			return fmt.Errorf("no UART: %w", err)
		}
		port = detected
	}
	uartMs := int(time.Since(t0uart).Milliseconds())
	setupResults = append(setupResults, station.SetupMeasured("uart", "PASS",
		uartMs, 0, 5000, "ms",
		fmt.Sprintf("%s @ %d baud (detected in %dms)", port, *baud, uartMs),
		uartMs))

	now := time.Now().UTC()
	tsStr := now.Format("20060102-150405")
	runName := fmt.Sprintf("RF-%s_%s",
		strings.ToUpper(strings.ReplaceAll(*dutID, " ", "-")), tsStr)

	fmt.Println("=== RF Radio Validation ===")
	fmt.Printf("  Station: %s (%s)\n", station.StationID, station.StationLocation)
	fmt.Printf("  UART:    %s @ %d\n", port, *baud)
	fmt.Printf("  DUT ID:  %s\n", *dutID)
	fmt.Printf("  Board:   %s\n", *board)
	fmt.Printf("  Run:     %s\n", runName)
	fmt.Println()

	runDir, _ := filepath.Abs(filepath.Join(*outputDir, runName))
	if err := os.MkdirAll(runDir, 0755); err != nil {
		return fmt.Errorf("create run dir: %w", err)
	}

	// Step 1: UART rf_test
	fmt.Println("--- [1/2] UART RF Tests ---")
	uartResults, meta, err := runUARTTests(port, *baud, *timeout)
	if err != nil {
		return fmt.Errorf("UART rf_test: %w", err)
	}
	fmt.Printf("  UART: %d tests\n\n", len(uartResults))

	// Step 2: Host-side BLE suite
	var bleResults []station.TestResult
	if !*skipBLE {
		fmt.Println("--- [2/2] Host BLE Suite (throughput/PER/stability/bond) ---")
		t0scripts := time.Now()
		scriptsDir, err := extractScripts()
		if err != nil {
			return fmt.Errorf("extract scripts: %w", err)
		}
		defer os.RemoveAll(scriptsDir)
		scriptFiles, _ := os.ReadDir(scriptsDir)
		setupResults = append(setupResults, station.SetupMeasured("ble_suite_extract", "PASS",
			len(scriptFiles), 1, 100, "files",
			fmt.Sprintf("%d files extracted to %s", len(scriptFiles), scriptsDir),
			int(time.Since(t0scripts).Milliseconds())))

		bleResults, err = runBLESuite(scriptsDir, port, runDir, *bleName,
			*blePackets, *bleDuration, *bleBondCycles)
		if err != nil {
			fmt.Fprintf(os.Stderr, "  WARNING: BLE suite error: %v\n", err)
		}
		fmt.Printf("  BLE suite: %d tests\n\n", len(bleResults))
	} else {
		fmt.Println("--- [2/2] Host BLE Suite — SKIPPED ---\n")
	}

	// Read hardware identity for teardown result + manifest
	deviceID := *dutID
	serialNumber := ""
	if id, ok := meta["device_id"]; ok && id != "" {
		deviceID = id
		serialNumber = id
	}

	hwIDs := station.HardwareIDs{}
	var teardownResults []station.TestResult
	if jlinkSerial != "" {
		t0hw := time.Now()
		hwIDs.ChipUID = station.ReadChipUID(jlinkSerial)
		hwIDs.Serial = station.ReadUICRSerial(jlinkSerial)
		ficr := station.ReadFICRInfo(jlinkSerial)
		hwIDs.FICRPart = ficr.FICRPart
		hwIDs.FICRVariant = ficr.FICRVariant
		hwIDs.FICRPackage = ficr.FICRPackage
		hwIDs.FlashKB = ficr.FlashKB
		hwIDs.RAMKB = ficr.RAMKB
		hwIDs.BTAddr = ficr.BTAddr
		if hwIDs.ChipUID != "" {
			deviceID = hwIDs.ChipUID
		}
		if hwIDs.Serial != "" {
			serialNumber = hwIDs.Serial
		}
		idFields := 0
		for _, v := range []string{hwIDs.ChipUID, hwIDs.Serial, hwIDs.BTAddr, hwIDs.FICRPart, hwIDs.FICRVariant} {
			if v != "" {
				idFields++
			}
		}
		idDetail := fmt.Sprintf("chip_uid=%s serial=%s bt=%s part=%s variant=%s",
			hwIDs.ChipUID, hwIDs.Serial, hwIDs.BTAddr, hwIDs.FICRPart, hwIDs.FICRVariant)
		teardownResults = append(teardownResults, station.TeardownMeasured("hw_identity", "PASS",
			idFields, 1, 5, "fields",
			idDetail, int(time.Since(t0hw).Milliseconds())))
	}

	// Merge results: setup + UART tests + BLE tests + teardown
	var allResults []station.TestResult
	allResults = append(allResults, setupResults...)
	allResults = append(allResults, uartResults...)
	allResults = append(allResults, bleResults...)
	allResults = append(allResults, teardownResults...)

	summary := station.FCTSummary{Total: len(allResults)}
	for _, r := range allResults {
		switch r.Verdict {
		case "PASS":
			summary.Pass++
		case "FAIL":
			summary.Fail++
		case "SKIP":
			summary.Skip++
		}
	}
	if summary.Fail > 0 {
		summary.Verdict = "FAIL"
	} else {
		summary.Verdict = "PASS"
	}

	fctData := station.FCTResults{
		Timestamp: now.Format("2006-01-02T15:04:05Z"),
		Results:   allResults,
		Summary:   summary,
	}
	fctJSON, _ := json.MarshalIndent(fctData, "", "  ")
	if err := os.WriteFile(filepath.Join(runDir, "rf_results.json"), fctJSON, 0644); err != nil {
		return fmt.Errorf("write results: %w", err)
	}

	var elapsed float64
	for _, r := range allResults {
		elapsed += float64(r.DurationMs) / 1000.0
	}

	manifest := station.RunManifest{
		RunID:        runName,
		Timestamp:    now.Format("2006-01-02T15:04:05Z"),
		ProgramID:    station.ProgramID,
		Stage:        phase.Stage,
		Purpose:      phase.Purpose,
		DeviceID:     deviceID,
		SerialNumber: serialNumber,
		HWIDs:        hwIDs,
		Board:        *board,
		Firmware:     station.FirstNonEmpty(meta["fw"], station.FwVersionString()),
		FWHash:       station.HashAppHex,
		Host:         station.StationID,
		Operator:     station.StationOperator,
		Location:     station.StationLocation,
		PartNumber:   "OMI-CV1-NRF5340",
		ProductName:  station.FirstNonEmpty(station.ProductName, "Omi CV1 Wearable"),
		ReleaseVersion: station.ReleaseVersionString(),
		ReleaseID:     station.ReleaseIDString(),
		ProgramVer:   station.ProgramVersionString(),
		StationVer:   station.StationVersionString(),
		Overall:      summary.Verdict,
		Passed:       summary.Pass,
		Failed:       summary.Fail,
		Skipped:      summary.Skip,
		Total:        summary.Total,
		ElapsedS:     elapsed,
		Gates:        map[string]station.Gate{phase.Stage: {Verdict: summary.Verdict}},
		Meta:         meta,
	}

	manifestJSON, _ := json.MarshalIndent(manifest, "", "  ")
	if err := os.WriteFile(filepath.Join(runDir, "manifest.json"), manifestJSON, 0644); err != nil {
		return fmt.Errorf("write manifest: %w", err)
	}

	fmt.Printf("\n%s\n", strings.Repeat("=", 50))
	fmt.Printf("RF: %dP / %dF / %dS  Overall: %s\n", summary.Pass, summary.Fail, summary.Skip, summary.Verdict)
	fmt.Printf("%s\n", strings.Repeat("=", 50))
	for _, r := range allResults {
		icon := shortVerdict(r.Verdict)
		detail := ""
		if r.Detail != "" {
			detail = " — " + r.Detail
		}
		fmt.Printf("  [%s] %-20s%s\n", icon, r.TestID, detail)
	}

	if *noEncrypt {
		fmt.Printf("\nRun dir: %s\n", runDir)
	} else if station.AgePublicKey != "" {
		fmt.Println()
		agePath, err := station.EncryptRunDir(runDir)
		if err != nil {
			return fmt.Errorf("encrypt: %w", err)
		}
		fmt.Printf("Encrypted: %s\n", agePath)
		os.RemoveAll(runDir)
	} else {
		fmt.Printf("\nRun dir: %s\n", runDir)
		fmt.Println("WARNING: no age key — results saved in plaintext (dev mode)")
	}

	return nil
}

func cmdAll(args []string) error {
	fs := flag.NewFlagSet("all", flag.ExitOnError)
	uart := fs.String("uart", "", "UART device path")
	jlink := fs.String("jlink", "", "J-Link serial number")
	baud := fs.Int("baud", 230400, "UART baud rate")
	dutID := fs.String("dut-id", "DUT001", "Device under test ID")
	board := fs.String("board", "Omi CV1", "Board name")
	outputDir := fs.String("output", "runs", "Output directory")
	timeout := fs.Int("timeout", 120, "UART test timeout")
	noFlash := fs.Bool("no-flash", false, "Skip flash step")
	noUpload := fs.Bool("no-upload", false, "Skip upload step")
	serverURL := fs.String("server", "", "Override upload server URL")
	bleName := fs.String("ble-name", "Omi FCT", "BLE device name")
	blePackets := fs.Int("ble-packets", 1000, "PER packet count")
	bleDuration := fs.Int("ble-duration", 120, "Stability soak seconds")
	bleBondCycles := fs.Int("ble-bond-cycles", 1, "Bond/pair cycles")
	skipBLE := fs.Bool("skip-ble", false, "Skip host-side BLE suite")
	fs.Parse(args)

	if err := station.ValidateStation(); err != nil {
		return err
	}

	start := time.Now()
	steps := 4
	if *noFlash {
		steps--
	}
	if *noUpload {
		steps--
	}

	fmt.Println(strings.Repeat("=", 60))
	fmt.Printf("  omi-rf — Full Pipeline  [Station: %s]\n", station.StationID)
	fmt.Printf("  Phase: RF  DUT: %s  Board: %s\n", *dutID, *board)
	fmt.Println(strings.Repeat("=", 60))
	fmt.Println()

	step := 1
	var flashSetup []station.TestResult
	if !*noFlash {
		fmt.Printf("[%d/%d] Flash RF firmware\n", step, steps)
		t0flash := time.Now()
		var flashArgs []string
		if *jlink != "" {
			flashArgs = append(flashArgs, "--jlink", *jlink)
		}
		if err := station.CmdFlash(flashArgs); err != nil {
			return fmt.Errorf("flash: %w", err)
		}
		flashMs := int(time.Since(t0flash).Milliseconds())
		flashSec := float64(flashMs) / 1000.0
		fwSizeKB := len(station.AppHex())/1024 + len(station.NetHex())/1024
		detail := fmt.Sprintf("%.1fs, APP+NET %dKB (sha256=%s)", flashSec, fwSizeKB, station.HashAppHex)
		if station.HashAppHex == "" {
			detail = fmt.Sprintf("%.1fs, RF firmware flashed and verified", flashSec)
		}
		flashSetup = append(flashSetup, station.SetupMeasured("flash", "PASS",
			flashSec, 0.1, 120.0, "seconds",
			detail, flashMs))
		fmt.Println()
		time.Sleep(3 * time.Second)
		step++
	}

	fmt.Printf("[%d/%d] Run RF tests\n", step, steps)
	runArgs := []string{
		"--baud", fmt.Sprintf("%d", *baud),
		"--dut-id", *dutID,
		"--board", *board,
		"--output", *outputDir,
		"--timeout", fmt.Sprintf("%d", *timeout),
		"--no-encrypt",
		"--ble-name", *bleName,
		"--ble-packets", fmt.Sprintf("%d", *blePackets),
		"--ble-duration", fmt.Sprintf("%d", *bleDuration),
		"--ble-bond-cycles", fmt.Sprintf("%d", *bleBondCycles),
	}
	if *uart != "" {
		runArgs = append(runArgs, "--uart", *uart)
	}
	if *jlink != "" {
		runArgs = append(runArgs, "--jlink", *jlink)
	}
	if *skipBLE {
		runArgs = append(runArgs, "--skip-ble")
	}
	if err := cmdRun(runArgs); err != nil {
		return fmt.Errorf("run: %w", err)
	}
	fmt.Println()
	step++

	if len(flashSetup) > 0 {
		if rfRunDir, err := findLatestRun(*outputDir, *dutID); err == nil {
			if injectErr := station.InjectResultsIntoRun(rfRunDir, flashSetup, nil, "rf"); injectErr != nil {
				fmt.Fprintf(os.Stderr, "  warning: could not inject flash results: %v\n", injectErr)
			}
		}
	}

	fmt.Printf("[%d/%d] Encrypt results\n", step, steps)
	runDir, err := findLatestRun(*outputDir, *dutID)
	if err != nil {
		return fmt.Errorf("find run dir: %w", err)
	}
	agePath, err := station.EncryptRunDir(runDir)
	if err != nil {
		return fmt.Errorf("encrypt: %w", err)
	}
	fmt.Printf("  Encrypted: %s\n", agePath)
	os.RemoveAll(runDir)
	fmt.Println()
	step++

	if !*noUpload {
		fmt.Printf("[%d/%d] Upload to server\n", step, steps)
		uploadArgs := []string{"--file", agePath}
		if *serverURL != "" {
			uploadArgs = append(uploadArgs, "--server", *serverURL)
		}
		if err := station.CmdUpload(uploadArgs); err != nil {
			fmt.Fprintf(os.Stderr, "  upload failed: %v\n", err)
		}
	}

	elapsed := time.Since(start)
	fmt.Println()
	fmt.Println(strings.Repeat("=", 60))
	fmt.Printf("  RF pipeline complete in %.1fs\n", elapsed.Seconds())
	fmt.Println(strings.Repeat("=", 60))

	return nil
}

func findLatestRun(outputDir, dutID string) (string, error) {
	prefix := "RF-" + strings.ToUpper(strings.ReplaceAll(dutID, " ", "-")) + "_"
	entries, err := os.ReadDir(outputDir)
	if err != nil {
		return "", err
	}
	for i := len(entries) - 1; i >= 0; i-- {
		if entries[i].IsDir() && strings.HasPrefix(entries[i].Name(), prefix) {
			return filepath.Join(outputDir, entries[i].Name()), nil
		}
	}
	return "", fmt.Errorf("no RF run found in %s", outputDir)
}
