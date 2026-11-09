package main

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"omi-test-station/station"
)

//go:embed embed/scripts
var scriptsFS embed.FS

//go:embed embed/firmware
var firmwareFS embed.FS

var phases = map[string]station.PhaseConfig{
	"fct": {
		ID: "fct", Name: "FCT", FullName: "Functional Component Test",
		Stage: "fct", Commands: []string{"autotest"},
		StartMark: "FCT_START", EndPrefix: "FCT_END", MetaPrefix: "FCT_META",
		Purpose: "FCT — Functional Component Tests", BinaryName: "omi-station",
	},
	"rf": {
		ID: "rf", Name: "RF", FullName: "RF Radio Validation",
		Stage: "rf", Commands: []string{"rf_test"},
		StartMark: "RF_TEST_START", EndPrefix: "RF_TEST_END", MetaPrefix: "",
		Purpose: "RF — BLE Radio Validation", BinaryName: "omi-station",
	},
	"acoustic": {
		ID: "acoustic", Name: "Acoustic", FullName: "Acoustic Quality Validation",
		Stage: "acoustic", Commands: []string{"acoustic noisefloor", "acoustic rms", "acoustic tone 1000"},
		StartMark: "", EndPrefix: "", MetaPrefix: "",
		Purpose: "Acoustic — Microphone Quality Validation", BinaryName: "omi-station",
	},
	"slt": {
		ID: "slt", Name: "SLT", FullName: "System Level Test",
		Stage: "slt", Commands: []string{"slt mic_to_sd 5", "slt mic_to_ble 5", "slt sd_to_ble"},
		StartMark: "SLT_START", EndPrefix: "SLT_END", MetaPrefix: "SLT_META",
		Purpose: "SLT — Audio Path End-to-End (mic→SD, mic→BLE, SD→BLE)", BinaryName: "omi-station",
	},
	"system": {
		ID: "system", Name: "System", FullName: "Production System Test",
		Stage: "system", Commands: nil,
		Purpose: "System — Production Firmware Integration + OTA Chain", BinaryName: "omi-station",
	},
}

func main() {
	if len(os.Args) < 2 {
		printTopUsage()
		os.Exit(2)
	}

	arg := os.Args[1]

	if arg == "help" || arg == "-h" || arg == "--help" {
		printTopUsage()
		return
	}
	if arg == "version" {
		fmt.Printf("omi-station %s\n", station.Version)
		return
	}

	phase, ok := phases[arg]
	if !ok {
		fmt.Fprintf(os.Stderr, "unknown phase: %s\n", arg)
		fmt.Fprintf(os.Stderr, "available: fct, rf, acoustic, slt, system\n\n")
		printTopUsage()
		os.Exit(2)
	}

	// Shift os.Args so the station library sees: [binary, command, ...flags]
	os.Args = append([]string{os.Args[0]}, os.Args[2:]...)

	if phase.ID == "system" {
		runSystem(phase)
	} else {
		runUART(phase)
	}
}

func runUART(phase station.PhaseConfig) {
	var appHex, netHex []byte

	for i, arg := range os.Args[1:] {
		if arg == "--app-hex" && i+1 < len(os.Args)-1 {
			data, err := os.ReadFile(os.Args[i+2])
			if err != nil {
				fmt.Fprintf(os.Stderr, "read app hex: %v\n", err)
				os.Exit(1)
			}
			appHex = data
		} else if arg == "--net-hex" && i+1 < len(os.Args)-1 {
			data, err := os.ReadFile(os.Args[i+2])
			if err != nil {
				fmt.Fprintf(os.Stderr, "read net hex: %v\n", err)
				os.Exit(1)
			}
			netHex = data
		}
	}

	// Strip --app-hex/--net-hex and their values from os.Args before delegating
	var cleanArgs []string
	cleanArgs = append(cleanArgs, os.Args[0])
	skip := false
	for _, arg := range os.Args[1:] {
		if skip {
			skip = false
			continue
		}
		if arg == "--app-hex" || arg == "--net-hex" {
			skip = true
			continue
		}
		cleanArgs = append(cleanArgs, arg)
	}
	os.Args = cleanArgs

	if len(appHex) == 0 {
		appHex = []byte{} // station.Run handles empty hex gracefully (flash disabled)
	}
	if len(netHex) == 0 {
		netHex = []byte{}
	}

	station.Run(phase, appHex, netHex)
}

// --- System phase: custom orchestration (BLE + OTA via embedded Python scripts) ---

func runSystem(phase station.PhaseConfig) {
	station.Init(phase, nil, nil)

	if len(os.Args) < 2 {
		printSystemUsage()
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
		if err := cmdSystemRun(args); err != nil {
			fmt.Fprintf(os.Stderr, "run: %v\n", err)
			os.Exit(1)
		}
	case "all":
		if err := cmdSystemAll(args); err != nil {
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
	case "doctor":
		station.CmdDoctor()
		checkPython()
	case "info":
		station.PrintInfo()
	case "version":
		fmt.Printf("omi-station system %s — %s\n", station.FwVersionString(), phase.FullName)
	case "help", "-h", "--help":
		printSystemUsage()
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n\n", cmd)
		printSystemUsage()
		os.Exit(2)
	}
}

func extractWorkspace() (string, error) {
	tmpDir, err := os.MkdirTemp("", "omi-station-system-*")
	if err != nil {
		return "", fmt.Errorf("create temp dir: %w", err)
	}

	if err := extractEmbedFS(scriptsFS, "embed/scripts", filepath.Join(tmpDir, "scripts")); err != nil {
		os.RemoveAll(tmpDir)
		return "", fmt.Errorf("extract scripts: %w", err)
	}

	if err := extractEmbedFS(firmwareFS, "embed/firmware", filepath.Join(tmpDir, "firmware")); err != nil {
		os.RemoveAll(tmpDir)
		return "", fmt.Errorf("extract firmware: %w", err)
	}

	configPath := filepath.Join(tmpDir, "config.toml")
	if err := generateConfig(configPath); err != nil {
		os.RemoveAll(tmpDir)
		return "", fmt.Errorf("generate config: %w", err)
	}

	return tmpDir, nil
}

func extractEmbedFS(fsys embed.FS, prefix, destDir string) error {
	return fs.WalkDir(fsys, prefix, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		rel, err := filepath.Rel(prefix, path)
		if err != nil {
			return err
		}
		dest := filepath.Join(destDir, rel)

		if d.IsDir() {
			return os.MkdirAll(dest, 0755)
		}

		data, err := fsys.ReadFile(path)
		if err != nil {
			return err
		}

		if d.Name() == ".gitkeep" {
			return nil
		}

		return os.WriteFile(dest, data, 0644)
	})
}

func generateConfig(path string) error {
	var b strings.Builder
	b.WriteString("[station]\n")
	fmt.Fprintf(&b, "id = %q\n", station.StationID)
	fmt.Fprintf(&b, "location = %q\n", station.StationLocation)
	b.WriteString("mac = \"\"\n")
	b.WriteString("\n[device]\n")
	b.WriteString("uart = \"\"\n")
	b.WriteString("jlink = \"\"\n")
	b.WriteString("\n[wats]\n")
	fmt.Fprintf(&b, "operator = %q\n", station.StationOperator)
	b.WriteString("company_logo = \"omi-logo.jpg\"\n")

	if station.UploadURL != "" {
		b.WriteString("\n[upload]\n")
		fmt.Fprintf(&b, "url = %q\n", station.UploadURL)
	}
	if station.AgePublicKey != "" {
		b.WriteString("\n[encryption]\n")
		fmt.Fprintf(&b, "age_public = %q\n", station.AgePublicKey)
	}

	return os.WriteFile(path, []byte(b.String()), 0644)
}

func stationEnv(runsDir, fwDir string) []string {
	env := os.Environ()
	env = append(env,
		"OMI_STATION_ID="+station.StationID,
		"OMI_STATION_LOCATION="+station.StationLocation,
		"OMI_OPERATOR="+station.StationOperator,
		"OMI_HOST="+station.StationID,
	)
	if runsDir != "" {
		env = append(env, "OMI_RUNS_DIR="+runsDir)
	}
	if fwDir != "" {
		env = append(env, "OMI_FW_DIR="+fwDir)
	}
	return env
}

func runPythonScript(workspace, script string, scriptArgs []string, runsDir string) error {
	scriptPath := filepath.Join(workspace, "scripts", script)
	if _, err := os.Stat(scriptPath); err != nil {
		return fmt.Errorf("script not found: %s", scriptPath)
	}

	allArgs := append([]string{"-I", scriptPath}, scriptArgs...)
	cmd := exec.Command("python3", allArgs...)
	cmd.Dir = workspace
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Env = stationEnv(runsDir, filepath.Join(workspace, "firmware"))

	return cmd.Run()
}

func cmdSystemRun(args []string) error {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	dutID := fs.String("dut-id", "DUT001", "Device under test ID")
	outputDir := fs.String("output", "runs", "Output directory")
	fwVersion := fs.String("fw-version", "", "Firmware version (default: from build)")
	runID := fs.String("run-id", "", "Custom run ID")
	noEncrypt := fs.Bool("no-encrypt", false, "Skip encryption")
	fs.Parse(args)

	if err := station.ValidateStation(); err != nil {
		return err
	}

	absOutput, err := filepath.Abs(*outputDir)
	if err != nil {
		return fmt.Errorf("resolve output dir: %w", err)
	}
	if err := os.MkdirAll(absOutput, 0755); err != nil {
		return fmt.Errorf("create output dir: %w", err)
	}

	ver := *fwVersion
	if ver == "" {
		ver = station.FwVersionString()
	}

	tsStr := time.Now().UTC().Format("20060102-150405")
	rid := *runID
	if rid == "" {
		rid = fmt.Sprintf("SYSTEM-%s_%s",
			strings.ToUpper(strings.ReplaceAll(*dutID, " ", "-")),
			tsStr)
	}

	fmt.Println("=== System Test Run ===")
	fmt.Printf("  Station:  %s (%s)\n", station.StationID, station.StationLocation)
	fmt.Printf("  DUT ID:   %s\n", *dutID)
	fmt.Printf("  Firmware: %s\n", ver)
	fmt.Printf("  Run:      %s\n", rid)
	fmt.Println()

	fmt.Println("Extracting embedded workspace...")
	workspace, err := extractWorkspace()
	if err != nil {
		return fmt.Errorf("extract workspace: %w", err)
	}
	defer os.RemoveAll(workspace)
	fmt.Printf("  Workspace: %s\n\n", workspace)

	fmt.Println("Computing firmware hashes...")
	fwHashes := computeFirmwareHashes(workspace)
	for name, hash := range fwHashes {
		fmt.Printf("  %s  %s\n", hash[:16]+"...", name)
	}
	fmt.Println()

	runDir := filepath.Join(absOutput, rid)

	// Step 1: Flash golden-base to establish known starting state
	fmt.Println("--- [1/4] Flash Golden-Base (known baseline) ---")
	flashGoldenArgs := []string{
		"--flash-golden",
		"--run-id", rid,
	}
	if err := runPythonScript(workspace, "ota_test_run.py", flashGoldenArgs, absOutput); err != nil {
		fmt.Fprintf(os.Stderr, "WARNING: golden-base flash failed: %v\n", err)
	}
	fmt.Println()

	// Step 2: OTA Chain Tests (device starts from golden-base)
	fmt.Println("--- [2/4] OTA Chain Tests ---")
	otaArgs := []string{
		"--chain",
		"--skip-initial-flash",
		"--run-id", rid,
	}
	otaFailed := false
	if err := runPythonScript(workspace, "ota_test_run.py", otaArgs, absOutput); err != nil {
		fmt.Fprintf(os.Stderr, "WARNING: OTA chain tests failed: %v\n", err)
		otaFailed = true
	}

	if otaFailed {
		exec.Command("pkill", "-9", "-f", "nrfjprog").Run()
		exec.Command("pkill", "-9", "-f", "jlinkarm").Run()
		exec.Command("pkill", "-9", "-f", "JLinkGUIServer").Run()
		time.Sleep(2 * time.Second)

		fmt.Println("  OTA failed — flashing target v3.0.21 directly via J-Link...")
		flashTargetArgs := []string{
			"--flash-target",
			"--run-id", rid,
		}
		if err := runPythonScript(workspace, "ota_test_run.py", flashTargetArgs, absOutput); err != nil {
			fmt.Fprintf(os.Stderr, "WARNING: fallback target flash failed: %v\n", err)
		}
	}
	fmt.Println()

	// Backup OTA outputs before BLE runs (BLE writes same filenames)
	for _, name := range []string{"system_results.json", "manifest.json", "report.html"} {
		src := filepath.Join(runDir, name)
		dst := filepath.Join(runDir, "_ota_"+name)
		if _, err := os.Stat(src); err == nil {
			os.Rename(src, dst)
		}
	}

	// Step 3: BLE Host Tests (device now on production FW — via OTA or fallback flash)
	fmt.Println("--- [3/4] BLE Host Tests ---")
	bleArgs := []string{
		"--run-id", rid,
		"--fw-version", ver,
	}
	if err := runPythonScript(workspace, "system_test_run.py", bleArgs, absOutput); err != nil {
		fmt.Fprintf(os.Stderr, "WARNING: BLE host tests failed: %v\n", err)
	}
	fmt.Println()

	// Rename BLE outputs before merging
	for _, name := range []string{"system_results.json", "manifest.json", "report.html"} {
		src := filepath.Join(runDir, name)
		dst := filepath.Join(runDir, "_ble_"+name)
		if _, err := os.Stat(src); err == nil {
			os.Rename(src, dst)
		}
	}

	// Step 4: Merge BLE + OTA into unified system_results.json + manifest.json
	fmt.Println("--- [4/4] Merging Results ---")
	if err := mergeRunResults(runDir, rid, ver, fwHashes); err != nil {
		fmt.Fprintf(os.Stderr, "WARNING: merge failed: %v\n", err)
	}

	fmt.Println("Generating artifact checksums...")
	if err := archiveRun(runDir, fwHashes); err != nil {
		fmt.Fprintf(os.Stderr, "WARNING: archive checksums failed: %v\n", err)
	} else {
		fmt.Printf("  Written: %s/checksums.sha256\n", runDir)
	}
	fmt.Println()

	if !*noEncrypt && station.AgePublicKey != "" {
		fmt.Println("Encrypting results...")
		if _, err := os.Stat(runDir); err == nil {
			agePath, encErr := station.EncryptRunDir(runDir)
			if encErr != nil {
				fmt.Fprintf(os.Stderr, "  encrypt %s: %v\n", rid, encErr)
			} else {
				fmt.Printf("  Encrypted: %s\n", agePath)
				os.RemoveAll(runDir)
			}
		}
	}

	fmt.Println()
	fmt.Println("=== System Test Complete ===")
	return nil
}

func mergeRunResults(runDir, runID, fwVersion string, fwHashes map[string]string) error {
	flashGoldenResults := readTestResults(filepath.Join(runDir, "_flash_golden_base_results.json"))
	flashTargetResults := readTestResults(filepath.Join(runDir, "_flash_target_results.json"))
	otaResults := readTestResults(filepath.Join(runDir, "_ota_system_results.json"))
	bleResults := readTestResults(filepath.Join(runDir, "_ble_system_results.json"))

	if len(bleResults) == 0 && len(otaResults) == 0 && len(flashGoldenResults) == 0 {
		return fmt.Errorf("no results from flash, OTA, or BLE")
	}

	var allResults []interface{}
	allResults = append(allResults, flashGoldenResults...)
	allResults = append(allResults, otaResults...)
	allResults = append(allResults, flashTargetResults...)
	allResults = append(allResults, bleResults...)

	passed, failed, skipped := 0, 0, 0
	for _, r := range allResults {
		rm, _ := r.(map[string]interface{})
		switch rm["verdict"] {
		case "PASS":
			passed++
		case "FAIL":
			failed++
		default:
			skipped++
		}
	}

	merged := map[string]interface{}{
		"timestamp": time.Now().UTC().Format("2006-01-02T15:04:05Z"),
		"results":   allResults,
		"summary": map[string]interface{}{
			"total":   len(allResults),
			"passed":  passed,
			"failed":  failed,
			"skipped": skipped,
		},
	}

	data, err := json.MarshalIndent(merged, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal: %w", err)
	}
	if err := os.WriteFile(filepath.Join(runDir, "system_results.json"), data, 0644); err != nil {
		return err
	}

	overall := "PASS"
	if failed > 0 {
		overall = "FAIL"
	}

	bleMeta := readJSONFile(filepath.Join(runDir, "_ble_manifest.json"))
	otaMeta := readJSONFile(filepath.Join(runDir, "_ota_manifest.json"))

	fw := fwVersion
	if bleMeta != nil {
		if f, _ := bleMeta["firmware"].(string); f != "" {
			fw = f
		}
	}
	if otaMeta != nil {
		if f, _ := otaMeta["firmware"].(string); f != "" && f != fw {
			fw = fw + "," + f
		}
	}

	base := bleMeta
	if base == nil {
		base = otaMeta
	}
	if base == nil {
		base = map[string]interface{}{}
	}

	elapsed := 0.0
	if e, ok := bleMeta["elapsed_s"].(float64); ok {
		elapsed += e
	}
	if e, ok := otaMeta["elapsed_s"].(float64); ok {
		elapsed += e
	}

	manifest := map[string]interface{}{
		"run_id":       runID,
		"timestamp":    time.Now().UTC().Format("2006-01-02T15:04:05Z"),
		"stage":        "system",
		"purpose":      "Production firmware system tests — BLE host + OTA chain",
		"firmware":     fw,
		"device_id":    base["device_id"],
		"board":        base["board"],
		"host":         base["host"],
		"location":     base["location"],
		"station_id":   base["station_id"],
		"operator":     base["operator"],
		"part_number":  "OMI-CV1-NRF5340",
		"product_name": "Omi CV1 Wearable",
		"overall":      overall,
		"verdict":      overall,
		"passed":       passed,
		"failed":       failed,
		"skipped":      skipped,
		"total":        len(allResults),
		"elapsed_s":    elapsed,
		"firmware_hashes": fwHashes,
		"files": []map[string]string{
			{"name": "system_results.json"},
		},
	}

	mdata, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal manifest: %w", err)
	}
	if err := os.WriteFile(filepath.Join(runDir, "manifest.json"), mdata, 0644); err != nil {
		return err
	}

	fmt.Printf("  Merged: %d flash + %d OTA + %d BLE = %d total (%dP/%dF/%dS) → %s\n",
		len(flashGoldenResults)+len(flashTargetResults), len(otaResults), len(bleResults),
		len(allResults), passed, failed, skipped, overall)
	return nil
}

func readTestResults(path string) []interface{} {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var doc map[string]interface{}
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil
	}
	results, _ := doc["results"].([]interface{})
	return results
}

func readJSONFile(path string) map[string]interface{} {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var doc map[string]interface{}
	json.Unmarshal(data, &doc)
	return doc
}

func sha256File(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func computeFirmwareHashes(workspace string) map[string]string {
	hashes := map[string]string{}
	fwDir := filepath.Join(workspace, "firmware")
	filepath.Walk(fwDir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(path))
		if ext == ".hex" || ext == ".zip" || ext == ".bin" {
			if h, err := sha256File(path); err == nil {
				rel, _ := filepath.Rel(fwDir, path)
				hashes[rel] = h
			}
		}
		return nil
	})
	return hashes
}

func archiveRun(runDir string, fwHashes map[string]string) error {
	checksums := map[string]string{}

	filepath.Walk(runDir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}
		rel, _ := filepath.Rel(runDir, path)
		if rel == "checksums.sha256" {
			return nil
		}
		if h, err := sha256File(path); err == nil {
			checksums[rel] = h
		}
		return nil
	})

	for name, hash := range fwHashes {
		checksums["firmware/"+name] = hash
	}

	var keys []string
	for k := range checksums {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var b strings.Builder
	for _, k := range keys {
		fmt.Fprintf(&b, "%s  %s\n", checksums[k], k)
	}
	return os.WriteFile(filepath.Join(runDir, "checksums.sha256"), []byte(b.String()), 0644)
}

func cmdSystemAll(args []string) error {
	allFS := flag.NewFlagSet("all", flag.ExitOnError)
	jlink := allFS.String("jlink", "", "J-Link serial number")
	dutID := allFS.String("dut-id", "DUT001", "Device under test ID")
	outputDir := allFS.String("output", "runs", "Output directory")
	configPath := allFS.String("config", "config.toml", "Config file path")
	fwVersion := allFS.String("fw-version", "", "Firmware version")
	noFlash := allFS.Bool("no-flash", false, "Skip flash step")
	noUpload := allFS.Bool("no-upload", false, "Skip upload step")
	serverURL := allFS.String("server", "", "Override upload server URL")
	allFS.Parse(args)

	if err := station.ValidateStation(); err != nil {
		return err
	}

	steps := 4
	if *noFlash {
		steps--
	}
	if *noUpload {
		steps--
	}

	start := time.Now()
	fmt.Println(strings.Repeat("=", 60))
	fmt.Printf("  omi-station system — Full Pipeline  [Station: %s]\n", station.StationID)
	fmt.Printf("  DUT: %s  Location: %s\n", *dutID, station.StationLocation)
	fmt.Println(strings.Repeat("=", 60))
	fmt.Println()

	step := 1

	if !*noFlash {
		fmt.Printf("[%d/%d] Flash production firmware\n", step, steps)
		flashArgs := []string{"--config", *configPath}
		if *jlink != "" {
			flashArgs = append(flashArgs, "--jlink", *jlink)
		}
		if err := station.CmdFlash(flashArgs); err != nil {
			return fmt.Errorf("flash step: %w", err)
		}
		fmt.Println()
		time.Sleep(3 * time.Second)
		step++
	}

	fmt.Printf("[%d/%d] Run System tests\n", step, steps)
	runArgs := []string{
		"--dut-id", *dutID,
		"--output", *outputDir,
		"--no-encrypt",
	}
	if *fwVersion != "" {
		runArgs = append(runArgs, "--fw-version", *fwVersion)
	}
	if err := cmdSystemRun(runArgs); err != nil {
		return fmt.Errorf("run step: %w", err)
	}
	fmt.Println()
	step++

	absOutput, _ := filepath.Abs(*outputDir)
	fmt.Printf("[%d/%d] Encrypt results\n", step, steps)
	var lastAge string
	entries, _ := os.ReadDir(absOutput)
	for _, e := range entries {
		if e.IsDir() && strings.HasPrefix(e.Name(), "SYSTEM-") {
			runPath := filepath.Join(absOutput, e.Name())
			agePath, encErr := station.EncryptRunDir(runPath)
			if encErr != nil {
				fmt.Fprintf(os.Stderr, "  encrypt %s: %v\n", e.Name(), encErr)
			} else {
				fmt.Printf("  Encrypted: %s\n", agePath)
				lastAge = agePath
				os.RemoveAll(runPath)
			}
		}
	}
	fmt.Println()
	step++

	if !*noUpload && lastAge != "" {
		fmt.Printf("[%d/%d] Upload to server\n", step, steps)
		uploadArgs := []string{"--file", lastAge}
		if *serverURL != "" {
			uploadArgs = append(uploadArgs, "--server", *serverURL)
		}
		if err := station.CmdUpload(uploadArgs); err != nil {
			fmt.Fprintf(os.Stderr, "  upload failed: %v\n", err)
			fmt.Println("  (encrypted files preserved for manual upload)")
		}
	}

	elapsed := time.Since(start)
	fmt.Println()
	fmt.Println(strings.Repeat("=", 60))
	fmt.Printf("  System pipeline complete in %.1fs\n", elapsed.Seconds())
	fmt.Println(strings.Repeat("=", 60))

	return nil
}

func checkPython() {
	fmt.Println()
	fmt.Println("Python environment:")
	py, err := exec.LookPath("python3")
	if err != nil {
		fmt.Println("  python3: NOT FOUND — required for BLE host and OTA tests")
		return
	}
	fmt.Printf("  python3: %s\n", py)

	for _, pkg := range []string{"bleak", "serial", "opuslib"} {
		cmd := exec.Command("python3", "-c", fmt.Sprintf("import %s; print(%s.__version__)", pkg, pkg))
		out, err := cmd.Output()
		if err != nil {
			fmt.Printf("  %s: NOT INSTALLED\n", pkg)
		} else {
			fmt.Printf("  %s: %s\n", pkg, strings.TrimSpace(string(out)))
		}
	}
}

func printTopUsage() {
	fmt.Printf(`omi-station %s — Unified Omi CV1 Manufacturing Test Station

Usage:
  omi-station <phase> <command> [options]

Phases:
  fct         Functional Component Test (UART)
  rf          BLE RF Characterization (UART)
  acoustic    Acoustic Quality Test (UART)
  slt         System Level Test (UART)
  system      Production System Test (BLE host + OTA chain)

Commands (all phases):
  flash       Flash firmware to device via nrfjprog + J-Link
  run         Run tests and save results
  all         Full pipeline: flash → run → encrypt → upload
  upload      Upload encrypted .age run to server
  dump        Download firmware or source from AnandFactory platform
  patch       Submit code changes via platform
  releases    List available releases
  doctor      Check prerequisites
  ports       List available serial ports
  info        Show station identity and config
  version     Print version
  help        Print this help

UART phase options (fct, rf, acoustic, slt):
  --app-hex <path>    Application .hex file (overrides embedded)
  --net-hex <path>    Network core .hex file (overrides embedded)

Examples:
  omi-station fct flash                 Flash FCT firmware
  omi-station fct run --dut-id DUT001   Run FCT tests
  omi-station fct all                   Full FCT pipeline
  omi-station system run                Run system tests (BLE + OTA)
  omi-station system all                Full system pipeline
  omi-station rf doctor                 Check RF prerequisites

Station identity and firmware hashes are burned at build time.
All test results are encrypted with age — only the server can decrypt.
`, station.Version)
}

func printSystemUsage() {
	sid := station.StationID
	if sid == "" {
		sid = "(NOT SET)"
	}
	fmt.Printf(`omi-station system %s — Omi CV1 Production System Test
Station: %s | Firmware: %s

Usage:
  omi-station system <command> [options]

Commands:
  flash       Flash production firmware to device via nrfjprog + J-Link
  run         Run system tests (BLE host + OTA chain) via embedded Python scripts
  all         Full pipeline: flash → run → encrypt → upload
  upload      Upload encrypted .age run to server
  dump        Download firmware or source from AnandFactory platform
  patch       Submit code changes to platform
  releases    List available releases on platform
  doctor      Check prerequisites (nrfjprog, J-Link, python3, BLE libs)
  ports       List available serial ports
  info        Show station identity, firmware hashes, security config
  version     Print version

Options (run):
  --dut-id <id>       Device under test identifier (default: DUT001)
  --output <dir>      Output directory for runs (default: ./runs)
  --fw-version <ver>  Firmware version (default: from build)
  --run-id <id>       Custom run ID
  --no-encrypt        Skip encryption

Options (all):
  --jlink <serial>    J-Link serial number
  --dut-id <id>       Device under test identifier
  --output <dir>      Output directory for runs
  --config <file>     Config file path (for flash step)
  --no-flash          Skip flash step
  --no-upload         Skip upload step

Python scripts (BLE host tests, OTA chain) are embedded and extracted at runtime.
`, station.FwVersionString(), sid, station.FwVersionString())
}
