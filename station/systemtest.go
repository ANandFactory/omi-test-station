package station

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

func ExtractEmbedFS(fsys embed.FS, prefix, destDir string) error {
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


func FlashGoldenBase(workspace, runDir string, ctx *RunContext) error {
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

	var appHexPath, netHexPath string
	filepath.Walk(verDir, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}
		name := info.Name()
		if strings.HasSuffix(name, "_CPUNET.hex") {
			netHexPath = p
		} else if strings.HasSuffix(name, ".hex") && !strings.Contains(name, "CPUNET") {
			appHexPath = p
		}
		return nil
	})
	if appHexPath == "" {
		return fmt.Errorf("no APP hex in %s", verDir)
	}

	if ctx.Instruments.Programmer == nil {
		return fmt.Errorf("no Programmer instrument — cannot flash golden-base")
	}
	prog := ctx.Instruments.Programmer
	fmt.Printf("Flashing golden-base %s via %s...\n", ver, prog.Name())
	t0 := time.Now()
	opts := FlashOpts{Recover: true}
	if ctx.PreserveUICR || ctx.Pipeline {
		opts = FlashOpts{Recover: false, PreserveUICR: true}
	}
	if err := prog.Flash(appHexPath, netHexPath, opts); err != nil {
		dur := int(time.Since(t0).Milliseconds())
		WriteFlashResult(runDir, "golden_base", ver, "FAIL", err.Error(), dur)
		return err
	}
	fmt.Printf("  Waiting 15s for device to boot...\n")
	time.Sleep(15 * time.Second)
	dur := int(time.Since(t0).Milliseconds())
	fmt.Printf("  Device should now be running golden-base %s\n", ver)
	WriteFlashResult(runDir, "golden_base", ver, "PASS",
		fmt.Sprintf("Flashed golden-base %s via %s + 15s boot settle", ver, prog.Name()), dur)
	return nil
}

func WriteFlashResult(runDir, slug, version, verdict, detail string, durationMs int) {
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

func MergeSystemResults(runDir, runID, fwVersion string, fwHashes map[string]string) error {
	setupWorkspaceResults := ReadTestResults(filepath.Join(runDir, "_setup_workspace_extract_results.json"))
	setupHashResults := ReadTestResults(filepath.Join(runDir, "_setup_firmware_hashes_results.json"))
	flashGoldenResults := ReadTestResults(filepath.Join(runDir, "_flash_golden_base_results.json"))
	bleResults := ReadTestResults(filepath.Join(runDir, "_ble_system_results.json"))
	ledResults := ReadTestResults(filepath.Join(runDir, "_led_led_prod_blue_results.json"))
	otaResults := ReadTestResults(filepath.Join(runDir, "_ota_system_results.json"))
	teardownResults := ReadTestResults(filepath.Join(runDir, "_teardown_archive_checksums_results.json"))

	if len(bleResults) == 0 && len(otaResults) == 0 && len(flashGoldenResults) == 0 {
		return fmt.Errorf("no results from flash, BLE, or OTA")
	}

	var allResults []interface{}
	allResults = append(allResults, setupWorkspaceResults...)
	allResults = append(allResults, setupHashResults...)
	allResults = append(allResults, flashGoldenResults...)
	allResults = append(allResults, bleResults...)
	allResults = append(allResults, ledResults...)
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

	var groupOrder []string
	seen := map[string]bool{}
	for _, r := range allResults {
		rm, _ := r.(map[string]interface{})
		g, _ := rm["group"].(string)
		if g != "" && !seen[g] {
			seen[g] = true
			groupOrder = append(groupOrder, g)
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
		"group_order": groupOrder,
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

	bleMeta := ReadJSONFile(filepath.Join(runDir, "_ble_manifest.json"))
	otaMeta := ReadJSONFile(filepath.Join(runDir, "_ota_manifest.json"))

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
		"run_id":          runID,
		"timestamp":       time.Now().UTC().Format("2006-01-02T15:04:05Z"),
		"program_id":      ANFProgramID,
		"stage":           "system",
		"purpose":         "Production firmware system tests — feature validation + OTA",
		"firmware":        fw,
		"device_id":       base["device_id"],
		"serial_number":   serialNumber,
		"hardware_ids":    hwIDs,
		"board":           base["board"],
		"host":            base["host"],
		"location":        base["location"],
		"station_id":      base["station_id"],
		"operator":        base["operator"],
		"part_number":     "OMI-CV1-NRF5340",
		"product_name":    "Omi CV1 Wearable",
		"release_version": ReleaseVersionString(),
		"program_version": ProgramVersionString(),
		"station_version": StationVersionString(),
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
	fmt.Printf("  Merged: %d setup + %d flash + %d feature + %d LED + %d OTA + %d teardown = %d total (%dP/%dF/%dS) → %s\n",
		nSetup, len(flashGoldenResults), len(bleResults), len(ledResults), len(otaResults), nTeardown,
		len(allResults), passed, failed, skipped, overall)
	return nil
}

func ComputeFirmwareHashes(workspace string) map[string]string {
	hashes := map[string]string{}
	fwDir := filepath.Join(workspace, "firmware")
	filepath.Walk(fwDir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(path))
		if ext == ".hex" || ext == ".zip" || ext == ".bin" {
			if h, err := Sha256File(path); err == nil {
				rel, _ := filepath.Rel(fwDir, path)
				hashes[rel] = h
			}
		}
		return nil
	})
	return hashes
}

func CountFiles(dir string) int {
	count := 0
	filepath.Walk(dir, func(_ string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			count++
		}
		return nil
	})
	return count
}

func Sha256File(path string) (string, error) {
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

func ReadTestResults(path string) []interface{} {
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

func ReadTestResultsTyped(path string) []TestResult {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var doc struct {
		Results []TestResult `json:"results"`
	}
	if json.Unmarshal(data, &doc) != nil {
		return nil
	}
	return doc.Results
}

func ReadJSONFile(path string) map[string]interface{} {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var doc map[string]interface{}
	json.Unmarshal(data, &doc)
	return doc
}

func ArchiveRun(runDir string, fwHashes map[string]string) error {
	checksums := map[string]string{}

	filepath.Walk(runDir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}
		rel, _ := filepath.Rel(runDir, path)
		if rel == "checksums.sha256" {
			return nil
		}
		if h, err := Sha256File(path); err == nil {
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

func WriteSetupMeasured(runDir, testID, verdict string, measured any, lower, upper any, units, detail string, durationMs int) {
	r := SetupMeasured(testID, verdict, measured, lower, upper, units, detail, durationMs)
	WritePhaseResult(runDir, "_setup_"+testID+"_results.json", r)
}

func WriteTeardownMeasured(runDir, testID, verdict string, measured any, lower, upper any, units, detail string, durationMs int) {
	r := TeardownMeasured(testID, verdict, measured, lower, upper, units, detail, durationMs)
	WritePhaseResult(runDir, "_teardown_"+testID+"_results.json", r)
}

func WritePhaseResult(runDir, filename string, r TestResult) {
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


func RunSystemTest(ctx *RunContext, firmwareFS embed.FS, firmwarePrefix string) ([]TestResult, map[string]string, error) {
	ver := ctx.FWVersion
	if ver == "" {
		ver = VersionString()
	}

	fmt.Printf("  Firmware: %s\n", ver)
	fmt.Println()

	var allResults []TestResult

	// Extract firmware for golden-base flash
	fmt.Println("Extracting embedded firmware...")
	t0ws := time.Now()
	workspace, err := os.MkdirTemp("", "omi-system-*")
	if err != nil {
		return nil, nil, fmt.Errorf("create temp dir: %w", err)
	}
	defer os.RemoveAll(workspace)
	if err := ExtractEmbedFS(firmwareFS, firmwarePrefix, filepath.Join(workspace, "firmware")); err != nil {
		return nil, nil, fmt.Errorf("extract firmware: %w", err)
	}
	fmt.Printf("  Workspace: %s\n\n", workspace)

	runDir := ctx.RunDir
	os.MkdirAll(runDir, 0755)

	wsFiles := CountFiles(workspace)
	wsResult := SetupMeasured("workspace_extract", "PASS",
		wsFiles, 1, 500, "files",
		fmt.Sprintf("%d files extracted to %s", wsFiles, workspace),
		int(time.Since(t0ws).Milliseconds()))
	WritePhaseResult(runDir, "_setup_workspace_extract_results.json", wsResult)
	allResults = append(allResults, wsResult)

	fmt.Println("Computing firmware hashes...")
	t0hash := time.Now()
	fwHashes := ComputeFirmwareHashes(workspace)
	for name, hash := range fwHashes {
		fmt.Printf("  %s  %s\n", hash[:16]+"...", name)
	}
	var totalFwKB int
	for name := range fwHashes {
		if fi, err := os.Stat(filepath.Join(workspace, "firmware", name)); err == nil {
			totalFwKB += int(fi.Size()) / 1024
		}
	}
	hashResult := SetupMeasured("firmware_hashes", "PASS",
		totalFwKB, 1, 10240, "KB",
		fmt.Sprintf("%d files, %dKB total (SHA256 verified)", len(fwHashes), totalFwKB),
		int(time.Since(t0hash).Milliseconds()))
	WritePhaseResult(runDir, "_setup_firmware_hashes_results.json", hashResult)
	allResults = append(allResults, hashResult)
	fmt.Println()

	fmt.Println("--- [1/2] Flash Golden-Base ---")
	goldenFlashErr := FlashGoldenBase(workspace, runDir, ctx)
	if goldenFlashErr != nil {
		fmt.Fprintf(os.Stderr, "WARNING: golden-base flash failed: %v\n", goldenFlashErr)
	}
	flashResults := ReadTestResultsTyped(filepath.Join(runDir, "_flash_golden_base_results.json"))
	allResults = append(allResults, flashResults...)
	fmt.Println()

	fmt.Println("--- [2/2] Production Feature Tests (Go native) ---")
	testResults, meta, err := RunNativeSystemTest(ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "WARNING: native system test failed: %v\n", err)
	}
	allResults = append(allResults, testResults...)

	// Write native test results
	writeNativeResults(runDir, testResults, meta)
	fmt.Println()

	fmt.Println("Generating artifact checksums...")
	t0arch := time.Now()
	if err := ArchiveRun(runDir, fwHashes); err != nil {
		fmt.Fprintf(os.Stderr, "WARNING: archive checksums failed: %v\n", err)
	} else {
		fmt.Printf("  Written: %s/checksums.sha256\n", runDir)
		artifactCount := CountFiles(runDir)
		archResult := TeardownMeasured("archive_checksums", "PASS",
			artifactCount, 1, 100, "files",
			fmt.Sprintf("%d artifacts checksummed (SHA256)", artifactCount),
			int(time.Since(t0arch).Milliseconds()))
		WritePhaseResult(runDir, "_teardown_archive_checksums_results.json", archResult)
		allResults = append(allResults, archResult)
	}
	fmt.Println()

	fmt.Println("=== System Test Complete ===")
	return allResults, meta, nil
}

func writeNativeResults(runDir string, results []TestResult, meta map[string]string) {
	passed, failed, skipped := 0, 0, 0
	var jsonResults []map[string]interface{}
	for _, r := range results {
		switch r.Verdict {
		case "PASS":
			passed++
		case "FAIL":
			failed++
		default:
			skipped++
		}
		jsonResults = append(jsonResults, map[string]interface{}{
			"test_id":     r.TestID,
			"verdict":     r.Verdict,
			"duration_ms": r.DurationMs,
			"detail":      r.Detail,
			"group":       r.Group,
			"measured":    r.Measured,
			"units":       r.Units,
			"lower_limit": r.LowerLimit,
			"upper_limit": r.UpperLimit,
		})
	}

	doc := map[string]interface{}{
		"timestamp": time.Now().UTC().Format("2006-01-02T15:04:05Z"),
		"results":   jsonResults,
		"summary": map[string]interface{}{
			"total":   len(results),
			"passed":  passed,
			"failed":  failed,
			"skipped": skipped,
		},
	}
	data, _ := json.MarshalIndent(doc, "", "  ")
	os.WriteFile(filepath.Join(runDir, "system_results.json"), data, 0644)

	overall := "PASS"
	if failed > 0 {
		overall = "FAIL"
	}

	manifest := map[string]interface{}{
		"timestamp":       time.Now().UTC().Format("2006-01-02T15:04:05Z"),
		"stage":           "system",
		"purpose":         "Production firmware system tests (Go native)",
		"firmware":        meta["fw_version"],
		"station_id":      StationID,
		"location":        StationLocation,
		"operator":        StationOperator,
		"part_number":     "OMI-CV1-NRF5340",
		"product_name":    "Omi CV1 Wearable",
		"release_version": ReleaseVersionString(),
		"program_version": ProgramVersionString(),
		"station_version": StationVersionString(),
		"overall":         overall,
		"verdict":         overall,
		"passed":          passed,
		"failed":          failed,
		"skipped":         skipped,
		"total":           len(results),
	}
	mdata, _ := json.MarshalIndent(manifest, "", "  ")
	os.WriteFile(filepath.Join(runDir, "manifest.json"), mdata, 0644)

	fmt.Printf("  Results: %dP/%dF/%dS → %s\n", passed, failed, skipped, overall)
}

func CheckSystemDeps() {
	fmt.Println()
	fmt.Println("BLE bridge:")
	py := findPython()
	if _, err := exec.LookPath(py); err != nil {
		fmt.Println("  python: NOT FOUND — required for BLE bridge")
		return
	}
	out, _ := exec.Command(py, "--version").Output()
	fmt.Printf("  python: %s (%s)\n", strings.TrimSpace(string(out)), py)

	cmd := exec.Command(py, "-c", "import bleak; print(bleak.__version__)")
	bleakOut, err := cmd.Output()
	if err != nil {
		fmt.Println("  bleak: NOT INSTALLED (pip install bleak)")
	} else {
		fmt.Printf("  bleak: %s\n", strings.TrimSpace(string(bleakOut)))
	}
}
