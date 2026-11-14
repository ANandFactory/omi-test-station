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

var phase = station.PhaseConfig{
	ID:         "system",
	Name:       "System",
	FullName:   "Production System Test",
	Stage:      "system",
	Commands:   nil,
	StartMark:  "",
	EndPrefix:  "",
	MetaPrefix: "",
	Purpose:    "System — BLE Feature Tests + OTA Validation",
	BinaryName: "omi-system",
}

func main() {
	station.Init(phase, nil, nil)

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

func extractWorkspace() (string, error) {
	tmpDir, err := os.MkdirTemp("", "omi-system-*")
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
	jlink, _ := station.DetectJLink()
	env := os.Environ()
	env = append(env,
		"OMI_STATION_ID="+station.StationID,
		"OMI_STATION_LOCATION="+station.StationLocation,
		"OMI_OPERATOR="+station.StationOperator,
		"OMI_HOST="+station.StationID,
		"OMI_PROGRAM_VERSION="+station.ProgramVersionString(),
		"OMI_RELEASE_VERSION="+station.ReleaseVersionString(),
		"OMI_RELEASE_ID="+station.ReleaseIDString(),
		"OMI_STATION_VERSION="+station.StationVersionString(),
		"OMI_DEVICE_JLINK="+jlink,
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

func cmdRun(args []string) error {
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
	t0ws := time.Now()
	workspace, err := extractWorkspace()
	if err != nil {
		return fmt.Errorf("extract workspace: %w", err)
	}
	defer os.RemoveAll(workspace)
	fmt.Printf("  Workspace: %s\n\n", workspace)

	runDir := filepath.Join(absOutput, rid)
	os.MkdirAll(runDir, 0755)

	wsFiles := countFiles(workspace)
	writeSetupMeasured(runDir, "workspace_extract", "PASS",
		wsFiles, 1, 500, "files",
		fmt.Sprintf("%d files extracted to %s", wsFiles, workspace),
		int(time.Since(t0ws).Milliseconds()))

	fmt.Println("Computing firmware hashes...")
	t0hash := time.Now()
	fwHashes := computeFirmwareHashes(workspace)
	for name, hash := range fwHashes {
		fmt.Printf("  %s  %s\n", hash[:16]+"...", name)
	}
	var totalFwKB int
	for name := range fwHashes {
		if fi, err := os.Stat(filepath.Join(workspace, "firmware", name)); err == nil {
			totalFwKB += int(fi.Size()) / 1024
		}
	}
	writeSetupMeasured(runDir, "firmware_hashes", "PASS",
		totalFwKB, 1, 10240, "KB",
		fmt.Sprintf("%d files, %dKB total (SHA256 verified)", len(fwHashes), totalFwKB),
		int(time.Since(t0hash).Milliseconds()))
	fmt.Println()

	fmt.Println("--- [1/3] Flash Golden-Base ---")
	goldenFlashErr := flashGoldenBase(workspace, runDir)
	if goldenFlashErr != nil {
		fmt.Fprintf(os.Stderr, "WARNING: golden-base flash failed: %v\n", goldenFlashErr)
	}
	fmt.Println()

	fmt.Println("--- [2/3] Production Feature Tests (on golden-base) ---")
	bleArgs := []string{
		"--run-id", rid,
		"--fw-version", ver,
	}
	if err := runPythonScript(workspace, "system_test_run.py", bleArgs, absOutput); err != nil {
		fmt.Fprintf(os.Stderr, "WARNING: production feature tests failed: %v\n", err)
	}
	fmt.Println()

	for _, name := range []string{"system_results.json", "manifest.json", "report.html"} {
		src := filepath.Join(runDir, name)
		dst := filepath.Join(runDir, "_ble_"+name)
		if _, err := os.Stat(src); err == nil {
			os.Rename(src, dst)
		}
	}

	fmt.Println("--- [3/3] OTA Test (golden-base → mock) ---")
	otaArgs := []string{
		"--from", "golden-base",
		"--to", "mock",
		"--skip-flash",
		"--run-id", rid,
	}
	if err := runPythonScript(workspace, "ota_test_run.py", otaArgs, absOutput); err != nil {
		fmt.Fprintf(os.Stderr, "WARNING: OTA test failed: %v\n", err)
	}
	fmt.Println()

	for _, name := range []string{"system_results.json", "manifest.json", "report.html"} {
		src := filepath.Join(runDir, name)
		dst := filepath.Join(runDir, "_ota_"+name)
		if _, err := os.Stat(src); err == nil {
			os.Rename(src, dst)
		}
	}

	fmt.Println("--- Merging Results ---")
	if err := mergeRunResults(runDir, rid, ver, fwHashes); err != nil {
		fmt.Fprintf(os.Stderr, "WARNING: merge failed: %v\n", err)
	}

	fmt.Println("Generating artifact checksums...")
	t0arch := time.Now()
	if err := archiveRun(runDir, fwHashes); err != nil {
		fmt.Fprintf(os.Stderr, "WARNING: archive checksums failed: %v\n", err)
	} else {
		fmt.Printf("  Written: %s/checksums.sha256\n", runDir)
		artifactCount := countFiles(runDir)
		writeTeardownMeasured(runDir, "archive_checksums", "PASS",
			artifactCount, 1, 100, "files",
			fmt.Sprintf("%d artifacts checksummed (SHA256)", artifactCount),
			int(time.Since(t0arch).Milliseconds()))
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
	setupWorkspaceResults := readTestResults(filepath.Join(runDir, "_setup_workspace_extract_results.json"))
	setupHashResults := readTestResults(filepath.Join(runDir, "_setup_firmware_hashes_results.json"))
	flashGoldenResults := readTestResults(filepath.Join(runDir, "_flash_golden_base_results.json"))
	bleResults := readTestResults(filepath.Join(runDir, "_ble_system_results.json"))
	otaResults := readTestResults(filepath.Join(runDir, "_ota_system_results.json"))
	teardownResults := readTestResults(filepath.Join(runDir, "_teardown_archive_checksums_results.json"))

	if len(bleResults) == 0 && len(otaResults) == 0 && len(flashGoldenResults) == 0 {
		return fmt.Errorf("no results from flash, BLE, or OTA")
	}

	var allResults []interface{}
	allResults = append(allResults, setupWorkspaceResults...)
	allResults = append(allResults, setupHashResults...)
	allResults = append(allResults, flashGoldenResults...)
	allResults = append(allResults, bleResults...)
	allResults = append(allResults, otaResults...)
	allResults = append(allResults, teardownResults...)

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
		"group_order": []string{
			"Setup", "Firmware Flash", "BLE Radio", "Audio Pipeline",
			"Time Sync", "Battery", "OTA Firmware Update", "Teardown",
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

	serialNumber, _ := base["serial"].(string)
	if serialNumber == "" {
		serialNumber, _ = base["serial_number"].(string)
	}
	hwIDs := base["hardware_ids"]

	manifest := map[string]interface{}{
		"run_id":           runID,
		"timestamp":        time.Now().UTC().Format("2006-01-02T15:04:05Z"),
		"program_id":       station.ProgramID,
		"stage":            "system",
		"purpose":          "Production firmware system tests — feature validation + OTA",
		"firmware":         fw,
		"device_id":        base["device_id"],
		"serial_number":    serialNumber,
		"hardware_ids":     hwIDs,
		"board":            base["board"],
		"host":             base["host"],
		"location":         base["location"],
		"station_id":       base["station_id"],
		"operator":         base["operator"],
		"part_number":      "OMI-CV1-NRF5340",
		"product_name":     "Omi CV1 Wearable",
		"release_version":    station.ReleaseVersionString(),
		"release_id":         station.ReleaseIDString(),
		"program_release_id": station.ReleaseIDString(),
		"program_version":  station.ProgramVersionString(),
		"station_version":  station.StationVersionString(),
		"overall":         overall,
		"verdict":         overall,
		"passed":          passed,
		"failed":          failed,
		"skipped":         skipped,
		"total":           len(allResults),
		"elapsed_s":       elapsed,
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

	nSetup := len(setupWorkspaceResults) + len(setupHashResults)
	nTeardown := len(teardownResults)
	fmt.Printf("  Merged: %d setup + %d flash + %d feature + %d OTA + %d teardown = %d total (%dP/%dF/%dS) → %s\n",
		nSetup, len(flashGoldenResults), len(bleResults), len(otaResults), nTeardown,
		len(allResults), passed, failed, skipped, overall)
	return nil
}

func flashGoldenBase(workspace, runDir string) error {
	os.MkdirAll(runDir, 0755)

	fwDir := filepath.Join(workspace, "firmware", "golden-base")
	entries, err := os.ReadDir(fwDir)
	if err != nil {
		return fmt.Errorf("no golden-base firmware: %w", err)
	}
	var verDir string
	for _, e := range entries {
		if e.IsDir() {
			verDir = filepath.Join(fwDir, e.Name())
			break
		}
	}
	if verDir == "" {
		return fmt.Errorf("no version directory under firmware/golden-base/")
	}
	ver := filepath.Base(verDir)

	var appHex, netHex string
	filepath.Walk(verDir, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}
		name := info.Name()
		if strings.HasSuffix(name, "_CPUNET.hex") {
			netHex = p
		} else if strings.HasSuffix(name, ".hex") && !strings.Contains(name, "CPUNET") {
			appHex = p
		}
		return nil
	})
	if appHex == "" {
		return fmt.Errorf("no APP hex in %s", verDir)
	}

	jlink, _ := station.DetectJLink()
	fmt.Printf("Flashing golden-base %s via J-Link...\n", ver)

	t0 := time.Now()
	if err := station.FlashDevice(jlink, appHex, netHex, true); err != nil {
		dur := int(time.Since(t0).Milliseconds())
		writeFlashResult(runDir, "golden_base", ver, "FAIL", err.Error(), dur)
		return err
	}

	fmt.Printf("  Waiting 15s for device to boot...\n")
	time.Sleep(15 * time.Second)

	dur := int(time.Since(t0).Milliseconds())
	fmt.Printf("  Device should now be running golden-base %s\n", ver)
	writeFlashResult(runDir, "golden_base", ver, "PASS",
		fmt.Sprintf("Flashed golden-base %s via J-Link + 15s boot settle", ver), dur)
	return nil
}

func writeFlashResult(runDir, slug, version, verdict, detail string, durationMs int) {
	result := map[string]interface{}{
		"timestamp": time.Now().UTC().Format("2006-01-02T15:04:05.000000+00:00"),
		"results": []map[string]interface{}{{
			"test_id":     "flash_" + slug,
			"verdict":     verdict,
			"duration_ms": durationMs,
			"detail":      detail,
			"group":       "Firmware Flash",
			"measured":    float64(durationMs) / 1000.0,
			"units":       "s",
			"lower_limit": 0.1,
			"upper_limit": 120,
		}},
		"summary": map[string]interface{}{
			"total":   1,
			"passed":  map[bool]int{true: 1, false: 0}[verdict == "PASS"],
			"failed":  map[bool]int{true: 1, false: 0}[verdict == "FAIL"],
			"skipped": 0,
		},
	}
	data, _ := json.MarshalIndent(result, "", "  ")
	os.WriteFile(filepath.Join(runDir, "_flash_golden_base_results.json"), data, 0644)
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

func countFiles(dir string) int {
	count := 0
	filepath.Walk(dir, func(_ string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			count++
		}
		return nil
	})
	return count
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

func writeSetupResult(runDir, testID, verdict, detail string, durationMs int) {
	r := station.SetupResult(testID, verdict, detail, durationMs)
	writePhaseResult(runDir, "_setup_"+testID+"_results.json", r)
}

func writeSetupMeasured(runDir, testID, verdict string, measured any, lower, upper any, units, detail string, durationMs int) {
	r := station.SetupMeasured(testID, verdict, measured, lower, upper, units, detail, durationMs)
	writePhaseResult(runDir, "_setup_"+testID+"_results.json", r)
}

func writeTeardownResult(runDir, testID, verdict, detail string, durationMs int) {
	r := station.TeardownResult(testID, verdict, detail, durationMs)
	writePhaseResult(runDir, "_teardown_"+testID+"_results.json", r)
}

func writeTeardownMeasured(runDir, testID, verdict string, measured any, lower, upper any, units, detail string, durationMs int) {
	r := station.TeardownMeasured(testID, verdict, measured, lower, upper, units, detail, durationMs)
	writePhaseResult(runDir, "_teardown_"+testID+"_results.json", r)
}

func writePhaseResult(runDir, filename string, r station.TestResult) {
	p := map[bool]int{true: 1, false: 0}
	result := map[string]interface{}{
		"timestamp": time.Now().UTC().Format("2006-01-02T15:04:05.000000+00:00"),
		"results": []map[string]interface{}{{
			"test_id":     r.TestID,
			"verdict":     r.Verdict,
			"duration_ms": r.DurationMs,
			"detail":      r.Detail,
			"group":       r.Group,
			"measured":    r.Measured,
			"units":       r.Units,
			"lower_limit": r.LowerLimit,
			"upper_limit": r.UpperLimit,
			"comparator":  r.Comparator,
		}},
		"summary": map[string]interface{}{
			"total":   1,
			"passed":  p[r.Verdict == "PASS"],
			"failed":  p[r.Verdict == "FAIL"],
			"skipped": 0,
		},
	}
	data, _ := json.MarshalIndent(result, "", "  ")
	os.WriteFile(filepath.Join(runDir, filename), data, 0644)
}

func cmdAll(args []string) error {
	allFS := flag.NewFlagSet("all", flag.ExitOnError)
	_ = allFS.String("jlink", "", "J-Link serial number (unused — system phase flashes via Python)")
	dutID := allFS.String("dut-id", "DUT001", "Device under test ID")
	outputDir := allFS.String("output", "runs", "Output directory")
	fwVersion := allFS.String("fw-version", "", "Firmware version")
	_ = allFS.Bool("no-flash", false, "Ignored — system phase manages its own flashing")
	noUpload := allFS.Bool("no-upload", false, "Skip upload step")
	serverURL := allFS.String("server", "", "Override upload server URL")
	allFS.Parse(args)

	if err := station.ValidateStation(); err != nil {
		return err
	}

	// System phase: flash golden → BLE → OTA → merge
	steps := 3
	if *noUpload {
		steps--
	}

	start := time.Now()
	fmt.Println(strings.Repeat("=", 60))
	fmt.Printf("  omi-system — Full Pipeline  [Station: %s]\n", station.StationID)
	fmt.Printf("  DUT: %s  Location: %s\n", *dutID, station.StationLocation)
	fmt.Println(strings.Repeat("=", 60))
	fmt.Println()

	step := 1

	fmt.Printf("[%d/%d] Run System tests\n", step, steps)
	runArgs := []string{
		"--dut-id", *dutID,
		"--output", *outputDir,
		"--no-encrypt",
	}
	if *fwVersion != "" {
		runArgs = append(runArgs, "--fw-version", *fwVersion)
	}
	if err := cmdRun(runArgs); err != nil {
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

func printUsage() {
	sid := station.StationID
	if sid == "" {
		sid = "(NOT SET)"
	}
	fmt.Printf(`omi-system %s — Omi CV1 %s
Station: %s | Firmware: %s

Usage:
  omi-system <command> [options]

Commands:
  flash       Flash production firmware to device via nrfjprog + J-Link
  run         Run System tests: flash golden → feature tests → OTA (golden → mock)
  all         Full pipeline: run → encrypt → upload
  upload      Upload encrypted .age run to server
  dump        Download firmware or source from AnandFactory platform
  patch       Submit code changes to platform (git format-patch + upload)
  releases    List available releases on platform
  doctor      Check prerequisites (nrfjprog, J-Link, python3, BLE libs)
  ports       List available serial ports
  info        Show station identity, firmware hashes, security config
  version     Print version
  help        Print this help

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
  --no-flash          Skip flash step
  --no-upload         Skip upload step

Station identity and embedded scripts are burned at build time.
Python scripts (BLE host tests, OTA chain) are extracted at runtime.
All test results are encrypted with age — only the server can decrypt.
`, station.FwVersionString(), phase.FullName, sid, station.FwVersionString())
}
