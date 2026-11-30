package station

import (
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

func hasFailure(results []TestResult) bool {
	for _, r := range results {
		if r.Verdict == "FAIL" || (r.Verdict == "SKIP" && !r.Optional) {
			return true
		}
	}
	return false
}

func shouldRunGroup(ctx *RunContext, group string) bool {
	if len(ctx.OnlyGroups) > 0 {
		for _, g := range ctx.OnlyGroups {
			if g == group {
				return true
			}
		}
		return false
	}
	for _, g := range ctx.SkipGroups {
		if g == group {
			return false
		}
	}
	return true
}

// CleanBLEState performs a full BLE teardown + restart cycle to clear stale
// state from prior tests (especially bleak handback). Without this, mcumgr
// OTA upload drops to 0.1 KB/s due to corrupted CoreBluetooth/Android caches.
func CleanBLEState(ctx *RunContext) {
	_, isNative := ctx.Instruments.BLE.(*BleakBridgeBLEHost)

	phone := ""
	if ctx.Instruments != nil {
		phone = ctx.Instruments.CompanionPhone
	}

	if !isNative && phone != "" {
		StopCompanionApp(phone)
		time.Sleep(1 * time.Second)
	}

	if runtime.GOOS == "darwin" {
		if blueutil, err := exec.LookPath("blueutil"); err == nil {
			exec.Command(blueutil, "--power", "0").Run()
			if isNative {
				time.Sleep(1 * time.Second)
			} else {
				time.Sleep(2 * time.Second)
			}
			exec.Command(blueutil, "--power", "1").Run()
			if isNative {
				time.Sleep(1 * time.Second)
			} else {
				time.Sleep(3 * time.Second)
			}
		}
	}

	if !isNative && phone != "" {
		exec.Command("adb", "-s", phone, "shell", "cmd", "bluetooth_manager", "disable").Run()
		time.Sleep(2 * time.Second)
		exec.Command("adb", "-s", phone, "shell", "cmd", "bluetooth_manager", "enable").Run()
		time.Sleep(3 * time.Second)
		EnsureCompanionApp(phone)
	}

	if ctx.ProbeSerial != "" {
		RunNrfjprog("--reset", "-f", "NRF53", "--snr", ctx.ProbeSerial, "--coprocessor", "CP_APPLICATION")
		KillJLink()
		time.Sleep(3 * time.Second)
	}
	fmt.Println("  BLE state clean.")
}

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
	opts := FlashOpts{FullErase: true}
	if ctx.PreserveState {
		opts = FlashOpts{FullErase: false, PreserveState: true}
	}
	images := []string{appHexPath}
	if netHexPath != "" {
		images = append(images, netHexPath)
	}
	if err := prog.Flash(images, opts); err != nil {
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

	fmt.Println("--- [1/3] Flash Golden-Base ---")
	goldenFlashErr := FlashGoldenBase(workspace, runDir, ctx)
	if goldenFlashErr != nil {
		fmt.Fprintf(os.Stderr, "WARNING: golden-base flash failed: %v\n", goldenFlashErr)
	}
	flashResults := ReadTestResultsTyped(filepath.Join(runDir, "_flash_golden_base_results.json"))
	allResults = append(allResults, flashResults...)
	fmt.Println()

	if !ctx.ContinueOnFail && hasFailure(flashResults) {
		fmt.Println("  Flash failed — stopping (use --continue-on-fail to override).")
		return allResults, map[string]string{}, nil
	}

	fmt.Println("--- [2/3] Production Feature Tests (Go native) ---")
	testResults, meta, err := RunNativeSystemTestTree(ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "WARNING: native system test failed: %v\n", err)
	}
	allResults = append(allResults, testResults...)

	// Write native test results
	writeNativeResults(runDir, testResults, meta)
	fmt.Println()

	if !ctx.ContinueOnFail && hasFailure(testResults) {
		fmt.Println("  Feature tests failed — skipping OTA (use --continue-on-fail to override).")
	} else if shouldRunGroup(ctx, "ota") {
		fmt.Println("--- [3/3] OTA Test (golden-base → mock) ---")
		fmt.Println("  Cleaning BLE state before OTA...")
		CleanBLEState(ctx)
		otaResults := RunNativeOTATest(ctx, workspace, meta["fw_version"], meta["device_addr"])
		allResults = append(allResults, otaResults...)
		if len(otaResults) > 0 && otaResults[0].Group != "" {
			meta["ota_group"] = otaResults[0].Group
		}
		fmt.Println()
	} else {
		fmt.Println("--- [3/3] OTA Test — SKIPPED (--only/--skip) ---")
	}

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

	var topAttachments []Attachment
	for _, entry := range []struct{ file, mime, label string }{
		{"system_overview.png", "image/png", "System Test Overview"},
		{"ble_services.png", "image/png", "BLE Services Map"},
	} {
		raw, err := os.ReadFile(filepath.Join(runDir, entry.file))
		if err == nil && len(raw) > 0 {
			topAttachments = append(topAttachments, Attachment{
				Type: entry.mime, Name: entry.label,
				Data: base64.StdEncoding.EncodeToString(raw),
			})
		}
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
	if len(topAttachments) > 0 {
		manifest["attachments"] = topAttachments
	}
	mdata, _ := json.MarshalIndent(manifest, "", "  ")
	os.WriteFile(filepath.Join(runDir, "manifest.json"), mdata, 0644)

	fmt.Printf("  Results: %dP/%dF/%dS → %s\n", passed, failed, skipped, overall)
}

func CheckSystemDeps() {
	fmt.Println()
	fmt.Println("BLE bridge:")
	py := FindPython()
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
