package provision

import (
	"embed"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"omi-test-station/station"
)

//go:embed embed/scripts
var scriptsFS embed.FS

type provisionPhase struct{}

func New() station.Phase { return &provisionPhase{} }

func (p *provisionPhase) Info() station.PhaseInfo {
	return station.PhaseInfo{
		ID:         "provision",
		Name:       "Provision",
		FullName:   "Device Provisioning",
		Stage:      "provision",
		Purpose:    "Provision — Device Identity + Serial Number Assignment",
		BinaryName: "omi-provision",
	}
}

func (p *provisionPhase) Run(ctx *station.RunContext) (*station.PhaseResult, error) {
	info := p.Info()
	result := &station.PhaseResult{
		Meta:       map[string]string{},
		GroupOrder: []string{"Setup", "Verify", "Teardown"},
	}

	ctx.DetectJLinkIfNeeded()

	if err := ctx.CreateRunDir(info.ID); err != nil {
		return result, fmt.Errorf("create run dir: %w", err)
	}
	ctx.PrintHeader(info.Name, info.FullName)

	scriptsDir, cleanup, err := ctx.ExtractScripts(scriptsFS, "embed/scripts")
	if err != nil {
		return result, fmt.Errorf("extract scripts: %w", err)
	}
	defer cleanup()

	testResults, meta, err := runProvision(ctx, scriptsDir)
	result.Meta = meta
	result.Results = append(result.Results, testResults...)
	if err != nil {
		return result, err
	}

	return result, nil
}

func (p *provisionPhase) Doctor() {
	checkDeps()
}

func runProvision(ctx *station.RunContext, scriptsDir string) ([]station.TestResult, map[string]string, error) {
	fmt.Printf("=== Device Provisioning ===\n")
	fmt.Printf("  Program: %s\n", station.ProgramVersionString())
	fmt.Printf("  Station: %s\n", station.StationVersionString())
	fmt.Println()

	jlink := ctx.JLink
	if jlink == "" {
		jlink, _ = station.DetectJLink()
	}
	if jlink == "" {
		return nil, nil, fmt.Errorf("no J-Link probe detected")
	}

	chipUID := station.ReadChipUID(jlink)
	serial := station.ReadUICRSerial(jlink)

	if serial != "" {
		fmt.Printf("  Chip UID:  %s\n", chipUID)
		fmt.Printf("  Serial:    %s\n", serial)
		fmt.Printf("  Status:    re-provisioning via platform API (recover → mint → write)\n\n")
	} else {
		fmt.Printf("  Chip UID:  %s\n", chipUID)
		fmt.Printf("  Serial:    (not provisioned)\n")
		fmt.Printf("  Status:    new device — provisioning via platform API\n\n")
	}

	pyRunsDir := filepath.Dir(ctx.RunDir)
	scriptPath := filepath.Join(scriptsDir, "provision.py")
	pyArgs := []string{"-I", scriptPath}

	env := os.Environ()
	envVars := map[string]string{
		"OMI_STATION_ID":       station.StationID,
		"OMI_STATION_LOCATION": station.StationLocation,
		"OMI_OPERATOR":         station.StationOperator,
		"OMI_PROGRAM_ID":       station.ANFProgramID,
		"OMI_PRODUCT_ID":       station.ANFProductID,
		"OMI_REVISION_ID":      station.ANFRevisionID,
		"OMI_BASE_URL":         station.ANFBaseURL,
		"OMI_AGE_PUBLIC_KEY":   station.ANFPublicKey,
		"OMI_AUTH_TOKEN":       station.ANFToken,
		"OMI_PROGRAM_VERSION":  station.ProgramVersionString(),
		"OMI_RELEASE_VERSION":  station.ReleaseVersionString(),
		"OMI_STATION_VERSION":  station.StationVersionString(),
		"OMI_RUNS_DIR":         pyRunsDir,
	}
	for k, v := range envVars {
		if v != "" {
			env = append(env, k+"="+v)
		}
	}

	cmd := exec.Command("python3", pyArgs...)
	cmd.Env = env
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Dir = scriptsDir

	pyErr := cmd.Run()

	results, meta := readProvisionResults(pyRunsDir, ctx.RunDir)

	if pyErr != nil {
		if len(results) == 0 {
			results = append(results, station.TestResult{
				TestID: "provision", Verdict: "FAIL", Detail: pyErr.Error(),
			})
		}
		return results, meta, pyErr
	}

	if len(results) == 0 {
		results = append(results, station.TestResult{
			TestID: "provision", Verdict: "PASS", Detail: "Device provisioned successfully",
		})
	}

	return results, meta, nil
}

// Phase returns the legacy PhaseDefinition for backward compatibility.
func Phase() station.PhaseDefinition {
	return station.PhaseDefinition{
		Config: station.PhaseConfig{
			ID:         "provision",
			Name:       "Provision",
			FullName:   "Device Provisioning",
			Stage:      "provision",
			Purpose:    "Provision — Device Identity + Serial Number Assignment",
			BinaryName: "omi-provision",
			Hooks: station.PhaseHooks{
				CustomTest:    provisionTest,
				ScriptsFS:     &scriptsFS,
				ScriptsPrefix: "embed/scripts",
				SkipUART:      true,
				SkipPreflight: true,
				SkipFlash:     true,
				Doctor:        checkDeps,
			},
		},
	}
}

func provisionTest(ctx *station.RunContext) ([]station.TestResult, map[string]string, error) {
	fmt.Printf("=== Device Provisioning ===\n")
	fmt.Printf("  Program: %s\n", station.ProgramVersionString())
	fmt.Printf("  Station: %s\n", station.StationVersionString())
	fmt.Println()

	jlink := ctx.JLink
	if jlink == "" {
		jlink, _ = station.DetectJLink()
	}
	if jlink == "" {
		return nil, nil, fmt.Errorf("no J-Link probe detected")
	}

	chipUID := station.ReadChipUID(jlink)
	serial := station.ReadUICRSerial(jlink)

	if serial != "" {
		fmt.Printf("  Chip UID:  %s\n", chipUID)
		fmt.Printf("  Serial:    %s\n", serial)
	} else {
		fmt.Printf("  Chip UID:  %s\n", chipUID)
		fmt.Printf("  Serial:    (not provisioned)\n")
	}

	if ctx.ScriptsDir == "" {
		return nil, nil, fmt.Errorf("no scripts directory — provisioning requires embedded scripts")
	}

	if serial != "" {
		fmt.Printf("  Status:    re-provisioning via platform API (recover → mint → write)\n\n")
	} else {
		fmt.Printf("  Status:    new device — provisioning via platform API\n\n")
	}

	// provision.py writes results to OMI_RUNS_DIR; point it at ctx.RunDir's parent
	// so we can find and read back the results
	pyRunsDir := filepath.Dir(ctx.RunDir)

	scriptPath := filepath.Join(ctx.ScriptsDir, "provision.py")
	pyArgs := []string{"-I", scriptPath}

	env := os.Environ()
	envVars := map[string]string{
		"OMI_STATION_ID":       station.StationID,
		"OMI_STATION_LOCATION": station.StationLocation,
		"OMI_OPERATOR":         station.StationOperator,
		"OMI_PROGRAM_ID":       station.ANFProgramID,
		"OMI_PRODUCT_ID":       station.ANFProductID,
		"OMI_REVISION_ID":      station.ANFRevisionID,
		"OMI_BASE_URL":         station.ANFBaseURL,
		"OMI_AGE_PUBLIC_KEY":   station.ANFPublicKey,
		"OMI_AUTH_TOKEN":       station.ANFToken,
		"OMI_PROGRAM_VERSION":  station.ProgramVersionString(),
		"OMI_RELEASE_VERSION":  station.ReleaseVersionString(),
		"OMI_STATION_VERSION":  station.StationVersionString(),
		"OMI_RUNS_DIR":         pyRunsDir,
	}
	for k, v := range envVars {
		if v != "" {
			env = append(env, k+"="+v)
		}
	}

	cmd := exec.Command("python3", pyArgs...)
	cmd.Env = env
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Dir = ctx.ScriptsDir

	pyErr := cmd.Run()

	// Read back provision results from the Python script's output
	results, meta := readProvisionResults(pyRunsDir, ctx.RunDir)

	if pyErr != nil {
		if len(results) == 0 {
			// No results file — create a synthetic FAIL so the phase appears in the report
			results = append(results, station.TestResult{
				TestID:  "provision",
				Verdict: "FAIL",
				Detail:  pyErr.Error(),
			})
		}
		return results, meta, pyErr
	}

	if len(results) == 0 {
		// Script succeeded but no results file — create a synthetic PASS
		results = append(results, station.TestResult{
			TestID:  "provision",
			Verdict: "PASS",
			Detail:  "Device provisioned successfully",
		})
	}

	return results, meta, nil
}

type pyProvisionResults struct {
	Results []struct {
		TestID     string `json:"test_id"`
		Verdict    string `json:"verdict"`
		Measured   any    `json:"measured"`
		LowerLimit any    `json:"lower_limit"`
		UpperLimit any    `json:"upper_limit"`
		Units      string `json:"units"`
		DurationMs int    `json:"duration_ms"`
		Detail     string `json:"detail"`
	} `json:"results"`
	ChipUID        string `json:"chip_uid"`
	Serial         string `json:"serial"`
	DeviceID       string `json:"device_id"`
	ActivationCode string `json:"activation_code"`
}

func readProvisionResults(runsDir, runDir string) ([]station.TestResult, map[string]string) {
	// Find the most recent PROVISION_* directory in runsDir
	entries, err := os.ReadDir(runsDir)
	if err != nil {
		return nil, nil
	}

	var provDir string
	for i := len(entries) - 1; i >= 0; i-- {
		e := entries[i]
		if e.IsDir() && strings.HasPrefix(e.Name(), "PROVISION_") {
			provDir = filepath.Join(runsDir, e.Name())
			break
		}
	}
	if provDir == "" {
		return nil, nil
	}

	data, err := os.ReadFile(filepath.Join(provDir, "provision_results.json"))
	if err != nil {
		return nil, nil
	}

	var parsed pyProvisionResults
	if err := json.Unmarshal(data, &parsed); err != nil {
		return nil, nil
	}

	var results []station.TestResult
	for _, r := range parsed.Results {
		results = append(results, station.TestResult{
			TestID:     r.TestID,
			Verdict:    r.Verdict,
			Measured:   r.Measured,
			LowerLimit: r.LowerLimit,
			UpperLimit: r.UpperLimit,
			Units:      r.Units,
			DurationMs: r.DurationMs,
			Detail:     r.Detail,
		})
	}

	meta := map[string]string{}
	if parsed.Serial != "" {
		meta["device_id"] = parsed.Serial
		meta["provision_serial"] = parsed.Serial
	}
	if parsed.ChipUID != "" {
		meta["chip_uid"] = parsed.ChipUID
	}
	if parsed.ActivationCode != "" {
		meta["activation_code"] = parsed.ActivationCode
	}

	// Move provision results into the phase run dir so the merger can find them
	srcResults := filepath.Join(provDir, "provision_results.json")
	dstResults := filepath.Join(runDir, "provision_results.json")
	if data, err := os.ReadFile(srcResults); err == nil {
		os.WriteFile(dstResults, data, 0644)
	}
	srcManifest := filepath.Join(provDir, "manifest.json")
	dstManifest := filepath.Join(runDir, "manifest.json")
	if data, err := os.ReadFile(srcManifest); err == nil {
		os.WriteFile(dstManifest, data, 0644)
	}
	// Clean up the Python script's run directory
	os.RemoveAll(provDir)

	return results, meta
}

func checkDeps() {
	out, err := exec.Command("python3", "--version").CombinedOutput()
	if err != nil {
		fmt.Println("  [WARN] python3 not found")
	} else {
		fmt.Printf("  [OK] %s\n", strings.TrimSpace(string(out)))
	}
	_, err = exec.Command("which", "nrfjprog").CombinedOutput()
	if err != nil {
		fmt.Println("  [WARN] nrfjprog not found (required for device provisioning)")
	} else {
		fmt.Println("  [OK] nrfjprog")
	}
}
