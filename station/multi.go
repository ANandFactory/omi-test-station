package station

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type PhaseDefinition struct {
	Config PhaseConfig
	AppHex []byte
	NetHex []byte
}

func RunMulti(binaryName string, phases []PhaseDefinition) {
	ValidatePlatformVars()
	for i := range phases {
		phases[i].Config.BinaryName = binaryName
		if IsPlatformMode() {
			phases[i].Config.StationOnly = true
		}
	}

	for _, p := range phases {
		if len(p.AppHex) > 0 {
			Init(p.Config, p.AppHex, p.NetHex)
			break
		}
	}
	if currentPhase.ID == "" && len(phases) > 0 {
		Init(phases[0].Config, nil, nil)
	}

	phaseMap := make(map[string]PhaseDefinition)
	for _, p := range phases {
		phaseMap[p.Config.ID] = p
	}

	if len(os.Args) < 2 {
		printMultiUsage(binaryName, phases)
		os.Exit(2)
	}

	cmd := os.Args[1]
	args := os.Args[2:]

	if p, ok := phaseMap[cmd]; ok {
		if len(args) < 1 {
			fmt.Fprintf(os.Stderr, "Usage: %s %s <command> [options]\n", binaryName, cmd)
			fmt.Fprintf(os.Stderr, "Commands: flash, run, upload, describe, doctor, info, version\n")
			os.Exit(2)
		}
		activatePhase(p)
		dispatchPhaseCmd(p.Config, args[0], args[1:])
		return
	}

	switch cmd {
	case "pipeline":
		runPipeline(binaryName, phases, args)
	case "doctor":
		multiDoctor(binaryName, phases)
	case "describe":
		multiDescribe(binaryName, phases)
	case "info":
		multiInfo(binaryName, phases)
	case "version":
		fmt.Printf("%s %s\n", binaryName, VersionString())
		fmt.Printf("Station: %s\n", StationVersionString())
		fmt.Println()
		for _, p := range phases {
			fmt.Printf("  %-20s %s\n", p.Config.ID, p.Config.FullName)
		}
	case "transcribe":
		if err := CmdTranscribe(args); err != nil {
			fmt.Fprintf(os.Stderr, "transcribe: %v\n", err)
			os.Exit(1)
		}
	case "ports":
		if err := CmdPorts(); err != nil {
			fmt.Fprintf(os.Stderr, "ports: %v\n", err)
			os.Exit(1)
		}
	case "help", "-h", "--help":
		printMultiUsage(binaryName, phases)
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n\n", cmd)
		printMultiUsage(binaryName, phases)
		os.Exit(2)
	}
}

func activatePhase(p PhaseDefinition) {
	Init(p.Config, p.AppHex, p.NetHex)
}

func dispatchPhaseCmd(phase PhaseConfig, cmd string, args []string) {
	switch cmd {
	case "flash":
		if err := CmdFlash(args); err != nil {
			fmt.Fprintf(os.Stderr, "flash: %v\n", err)
			os.Exit(1)
		}
	case "run":
		if err := CmdRun(args); err != nil {
			fmt.Fprintf(os.Stderr, "run: %v\n", err)
			os.Exit(1)
		}
	case "upload":
		if err := CmdUpload(args); err != nil {
			fmt.Fprintf(os.Stderr, "upload: %v\n", err)
			os.Exit(1)
		}
	case "describe":
		CmdDescribe()
	case "doctor":
		CmdDoctor()
		if phase.Hooks.Doctor != nil {
			phase.Hooks.Doctor()
		}
	case "info":
		PrintInfo()
	case "version":
		fmt.Printf("Program:  %s\n", ProgramVersionString())
		fmt.Printf("Station:  %s\n", StationVersionString())
	default:
		fmt.Fprintf(os.Stderr, "unknown phase command: %s\n", cmd)
		os.Exit(2)
	}
}

type pipelineResult struct {
	Name     string  `json:"name"`
	Phase    string  `json:"phase"`
	Verdict  string  `json:"verdict"`
	Duration float64 `json:"duration_s"`
	Error    string  `json:"error,omitempty"`
	RunDir   string  `json:"run_dir,omitempty"`
}

func runPipeline(binaryName string, phases []PhaseDefinition, args []string) {
	start := time.Now()
	fmt.Println(strings.Repeat("=", 60))
	fmt.Printf("  %s — Manufacturing Pipeline  [Station: %s]\n", binaryName, StationID)
	fmt.Printf("  Phases:")
	for i, p := range phases {
		if i > 0 {
			fmt.Print(" →")
		}
		fmt.Printf(" %s", p.Config.Name)
	}
	fmt.Println()
	fmt.Println(strings.Repeat("=", 60))
	fmt.Println()

	// --- Setup ---
	var setupTests []TestResult
	t0 := time.Now()
	if err := ValidateStation(); err != nil {
		setupTests = append(setupTests, SetupResult("station_validate", "FAIL",
			err.Error(), int(time.Since(t0).Milliseconds())))
		fmt.Fprintf(os.Stderr, "pipeline: %v\n", err)
		os.Exit(1)
	}
	setupTests = append(setupTests, SetupMeasured("station_validate", "PASS",
		int(time.Since(t0).Milliseconds()), 0, 5000, "ms",
		fmt.Sprintf("Station %s (%s) — %s", StationID, StationLocation, StationOperator),
		int(time.Since(t0).Milliseconds())))

	jlinkSerial, _ := DetectJLink()
	if jlinkSerial != "" {
		setupTests = append(setupTests, SetupResult("jlink_detect", "PASS",
			fmt.Sprintf("J-Link S/N: %s", jlinkSerial), 0))
	} else {
		setupTests = append(setupTests, SetupResult("jlink_detect", "FAIL",
			"No J-Link probe detected", 0))
	}

	hwIDs := HardwareIDs{}
	deviceID := "UNKNOWN"
	serialNumber := ""
	if jlinkSerial != "" {
		hwIDs.ChipUID = ReadChipUID(jlinkSerial)
		hwIDs.Serial = ReadUICRSerial(jlinkSerial)
		ficr := ReadFICRInfo(jlinkSerial)
		hwIDs.FICRPart = ficr.FICRPart
		hwIDs.FICRVariant = ficr.FICRVariant
		hwIDs.FICRPackage = ficr.FICRPackage
		hwIDs.FlashKB = ficr.FlashKB
		hwIDs.RAMKB = ficr.RAMKB
		hwIDs.BTAddr = ficr.BTAddr
		if hwIDs.Serial != "" {
			deviceID = hwIDs.Serial
			serialNumber = hwIDs.Serial
		} else if hwIDs.ChipUID != "" {
			deviceID = hwIDs.ChipUID
		}
		idDetail := fmt.Sprintf("chip_uid=%s serial=%s bt=%s part=%s",
			hwIDs.ChipUID, hwIDs.Serial, hwIDs.BTAddr, hwIDs.FICRPart)
		setupTests = append(setupTests, SetupResult("device_identity", "PASS",
			idDetail, 0))
	}

	InPipeline = true
	defer func() { InPipeline = false }()

	var results []pipelineResult
	allPass := true
	failedAt := -1

	for i, p := range phases {
		if i > 0 {
			cleanupJLinkProcesses()
		}

		activatePhase(p)

		phaseStart := time.Now()
		fmt.Printf("[%d/%d] %s\n", i+1, len(phases), p.Config.Name)
		fmt.Println(strings.Repeat("-", 40))

		LastRunVerdict = ""
		phaseErr := CmdRun(args)

		dur := time.Since(phaseStart)
		r := pipelineResult{
			Name:     p.Config.Name,
			Phase:    p.Config.ID,
			Duration: dur.Seconds(),
			RunDir:   LastRunDir,
		}

		if phaseErr != nil {
			r.Verdict = "FAIL"
			r.Error = phaseErr.Error()
			allPass = false
			failedAt = i
		} else if LastRunVerdict == "FAIL" {
			r.Verdict = "FAIL"
			r.Error = "test failures detected"
			allPass = false
			failedAt = i
		} else {
			r.Verdict = "PASS"
		}

		results = append(results, r)
		fmt.Println()

		if r.Verdict == "FAIL" {
			fmt.Printf("  %s FAILED — stopping pipeline.\n\n", p.Config.Name)
			break
		}
	}

	if failedAt >= 0 {
		failedName := phases[failedAt].Config.Name
		for j := failedAt + 1; j < len(phases); j++ {
			p := phases[j]
			results = append(results, pipelineResult{
				Name:    p.Config.Name,
				Phase:   p.Config.ID,
				Verdict: "SKIP",
				Error:   fmt.Sprintf("Skipped — %s failed", failedName),
			})
		}
	}

	// Re-read device identity after pipeline (provision may have changed it)
	if jlinkSerial != "" {
		cleanupJLinkProcesses()
		newSerial := ReadUICRSerial(jlinkSerial)
		if newSerial != "" {
			serialNumber = newSerial
			deviceID = newSerial
			hwIDs.Serial = newSerial
		}
		newUID := ReadChipUID(jlinkSerial)
		if newUID != "" {
			hwIDs.ChipUID = newUID
		}
	}

	elapsed := time.Since(start)

	fmt.Println(strings.Repeat("=", 60))
	fmt.Println("  Manufacturing Pipeline Summary")
	fmt.Println(strings.Repeat("=", 60))

	passed, failed, skipped := 0, 0, 0
	for _, r := range results {
		icon := "P"
		switch r.Verdict {
		case "FAIL":
			icon = "F"
			failed++
		case "SKIP":
			icon = "S"
			skipped++
		default:
			passed++
		}
		fmt.Printf("  [%s] %-20s %s  (%.1fs)\n", icon, r.Name, r.Verdict, r.Duration)
	}
	_ = skipped

	fmt.Println(strings.Repeat("-", 60))
	verdict := "PASS"
	if !allPass {
		verdict = "FAIL"
	}
	fmt.Printf("  Overall: %s  (%s)\n", verdict, formatPipelineDuration(elapsed))
	fmt.Println(strings.Repeat("=", 60))

	savePipelineReport(phases, results, setupTests, hwIDs, deviceID, serialNumber, verdict, elapsed)

	if !allPass {
		os.Exit(1)
	}
}

func savePipelineReport(phases []PhaseDefinition, phasesResult []pipelineResult, setupTests []TestResult, hwIDs HardwareIDs, deviceID, serialNumber, verdict string, elapsed time.Duration) {
	now := time.Now().UTC()
	tsStr := now.Format("20060102-150405")

	runName := fmt.Sprintf("MFG-%s_%s", strings.ToUpper(strings.ReplaceAll(deviceID, " ", "-")), tsStr)
	runDir := fmt.Sprintf("runs/%s", runName)
	phasesDir := filepath.Join(runDir, "phases")
	os.MkdirAll(phasesDir, 0755)

	var allTests []TestResult
	var groupOrder []string
	gates := map[string]Gate{}
	phaseRuns := map[string]string{}
	totalP, totalF, totalS := 0, 0, 0

	// --- Setup group ---
	groupOrder = append(groupOrder, "Pipeline > Setup")
	for i := range setupTests {
		setupTests[i].Group = "Pipeline > Setup"
		switch setupTests[i].Verdict {
		case "PASS":
			totalP++
		case "FAIL":
			totalF++
		case "SKIP":
			totalS++
		}
	}
	allTests = append(allTests, setupTests...)

	// --- Phase groups ---
	allFWHashes := map[string]string{}
	for _, pr := range phasesResult {
		gates[pr.Phase] = Gate{Verdict: pr.Verdict}

		if pr.RunDir == "" && pr.Verdict == "SKIP" {
			groupName := pr.Name + " > Skipped"
			groupOrder = append(groupOrder, groupName)
			allTests = append(allTests, TestResult{
				TestID:  pr.Phase + "_skipped",
				Verdict: "SKIP",
				Group:   groupName,
				Detail:  pr.Error,
			})
			totalS++
			continue
		}

		if pr.RunDir == "" {
			continue
		}

		phaseResults, phaseGroups := loadPhaseResults(pr.RunDir, pr.Name)
		for _, g := range phaseGroups {
			groupOrder = append(groupOrder, g)
		}
		for _, t := range phaseResults {
			switch t.Verdict {
			case "PASS":
				totalP++
			case "FAIL":
				totalF++
			case "SKIP":
				totalS++
			}
			allTests = append(allTests, t)
		}

		collectFWHashes(pr.RunDir, pr.Name, allFWHashes)

		dest := filepath.Join(phasesDir, filepath.Base(pr.RunDir))
		if err := os.Rename(pr.RunDir, dest); err == nil {
			phaseRuns[pr.Phase] = filepath.Base(pr.RunDir)
		}
	}

	// --- Teardown group ---
	groupOrder = append(groupOrder, "Pipeline > Teardown")
	mergeTest := TeardownResult("results_merge", "PASS",
		fmt.Sprintf("%d tests from %d phases merged", totalP+totalF+totalS, len(phasesResult)), 0)
	mergeTest.Group = "Pipeline > Teardown"
	allTests = append(allTests, mergeTest)
	totalP++

	mergedResults := FCTResults{
		Timestamp: now.Format(time.RFC3339),
		Results:   allTests,
		Summary: FCTSummary{
			Pass:    totalP,
			Fail:    totalF,
			Skip:    totalS,
			Total:   totalP + totalF + totalS,
			Verdict: verdict,
		},
		GroupOrder: groupOrder,
	}
	mergedJSON, _ := json.MarshalIndent(mergedResults, "", "  ")
	os.WriteFile(filepath.Join(runDir, "manufacturing_results.json"), mergedJSON, 0644)

	// Firmware version: use golden FW version (the version on the device after pipeline)
	fwVersion := GoldenFirmwareVersion()
	if fwVersion != "" {
		fwVersion = "v" + fwVersion
	} else {
		fwVersion = "MFG " + ReleaseVersionString()
	}

	manifest := RunManifest{
		RunID:          runName,
		Timestamp:      now.Format(time.RFC3339),
		ProgramID:      ANFProgramID,
		Stage:          "manufacturing",
		Purpose:        "Manufacturing Pipeline — Provision + FCT + System + Flash Golden",
		DeviceID:       deviceID,
		SerialNumber:   serialNumber,
		HWIDs:          hwIDs,
		Board:          "Omi CV1 nRF5340",
		Firmware:       fwVersion,
		Host:           StationID,
		Operator:       StationOperator,
		Location:       StationLocation,
		PartNumber:     "OMI-CV1-NRF5340",
		ProductName:    "Omi CV1 Wearable",
		ReleaseVersion: ReleaseVersionString(),
		ProgramVer:     ProgramVersionString(),
		StationVer:     StationVersionString(),
		Overall:        verdict,
		Passed:         totalP,
		Failed:         totalF,
		Skipped:        totalS,
		Total:          totalP + totalF + totalS,
		ElapsedS:       elapsed.Seconds(),
		ResultsFile:    "manufacturing_results.json",
		Gates:          gates,
		FirmwareHashes: allFWHashes,
		Meta:           phaseRuns,
	}
	manifestJSON, _ := json.MarshalIndent(manifest, "", "  ")
	os.WriteFile(filepath.Join(runDir, "manifest.json"), manifestJSON, 0644)

	fmt.Printf("\n  Merged report: %s (%d tests from %d phases)\n", runDir, len(allTests), len(phasesResult))

	if IsPlatformMode() {
		agePath, err := EncryptRunDir(runDir)
		if err != nil {
			fmt.Fprintf(os.Stderr, "  WARNING: encrypt failed: %v\n", err)
			return
		}
		os.RemoveAll(runDir)

		if err := UploadFile(agePath, ANFBaseURL+"/api/v1/upload", ANFToken); err != nil {
			fmt.Fprintf(os.Stderr, "  WARNING: upload failed: %v\n", err)
		}
	}
}

func collectFWHashes(runDir, phaseName string, dst map[string]string) {
	manifestPath := filepath.Join(runDir, "manifest.json")
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		return
	}
	var m RunManifest
	if err := json.Unmarshal(data, &m); err != nil {
		return
	}
	for k, v := range m.FirmwareHashes {
		dst[phaseName+" "+k] = v
	}
}

func loadPhaseResults(runDir string, phaseName string) ([]TestResult, []string) {
	prefix := phaseName + " > "

	entries, err := os.ReadDir(runDir)
	if err != nil {
		return nil, nil
	}

	var mainFile string
	for _, e := range entries {
		if e.Name() == "system_results.json" {
			mainFile = filepath.Join(runDir, e.Name())
			break
		}
	}
	if mainFile == "" {
		for _, e := range entries {
			if strings.HasSuffix(e.Name(), "_results.json") && !strings.HasPrefix(e.Name(), "_") {
				mainFile = filepath.Join(runDir, e.Name())
				break
			}
		}
	}

	if mainFile == "" {
		return nil, nil
	}

	data, err := os.ReadFile(mainFile)
	if err != nil {
		return nil, nil
	}

	var parsed FCTResults
	if err := json.Unmarshal(data, &parsed); err != nil {
		return nil, nil
	}

	var groups []string
	seen := map[string]bool{}
	for i := range parsed.Results {
		origGroup := parsed.Results[i].Group
		if origGroup == "" {
			origGroup = "Tests"
		}
		prefixedGroup := prefix + origGroup
		parsed.Results[i].Group = prefixedGroup
		if !seen[prefixedGroup] {
			seen[prefixedGroup] = true
			groups = append(groups, prefixedGroup)
		}
	}

	if len(parsed.GroupOrder) > 0 {
		groups = nil
		for _, g := range parsed.GroupOrder {
			groups = append(groups, prefix+g)
		}
	}

	return parsed.Results, groups
}

func multiDoctor(binaryName string, phases []PhaseDefinition) {
	fmt.Println(strings.Repeat("=", 60))
	fmt.Printf("  %s doctor — Manufacturing Station Health Check\n", binaryName)
	fmt.Println(strings.Repeat("=", 60))
	fmt.Println()

	CmdDoctor()

	for i, p := range phases {
		fmt.Printf("\n%s\n", strings.Repeat("-", 60))
		fmt.Printf("  [%d/%d] %s (%s)\n", i+1, len(phases), p.Config.Name, p.Config.ID)
		fmt.Printf("%s\n\n", strings.Repeat("-", 60))

		activatePhase(p)

		if p.Config.Hooks.Doctor != nil {
			p.Config.Hooks.Doctor()
		} else {
			fmt.Println("  (no extra checks)")
		}
	}

	fmt.Printf("\n%s\n", strings.Repeat("=", 60))
	fmt.Println("  Health check complete.")
	fmt.Println(strings.Repeat("=", 60))
}

func multiDescribe(binaryName string, phases []PhaseDefinition) {
	fmt.Println(strings.Repeat("=", 60))
	fmt.Printf("  %s describe — Embedded Contents\n", binaryName)
	fmt.Println(strings.Repeat("=", 60))

	for i, p := range phases {
		fmt.Printf("\n%s\n", strings.Repeat("-", 60))
		fmt.Printf("  [%d/%d] %s (%s)\n", i+1, len(phases), p.Config.Name, p.Config.ID)
		fmt.Printf("%s\n\n", strings.Repeat("-", 60))

		activatePhase(p)
		CmdDescribe()
	}

	fmt.Printf("\n%s\n", strings.Repeat("=", 60))
}

func multiInfo(binaryName string, phases []PhaseDefinition) {
	fmt.Printf("%s — Omi CV1 Manufacturing Station\n", binaryName)
	fmt.Printf("Station: %s\n\n", StationVersionString())

	if StationID != "" {
		bm := GetBuildManifest()
		fmt.Println("Station (burned at build time):")
		fmt.Printf("  ID:       %s\n", bm.StationID)
		fmt.Printf("  Location: %s\n", bm.Location)
		fmt.Printf("  Operator: %s\n", bm.Operator)
	}

	fmt.Printf("\nPhases: %d\n", len(phases))
	for i, p := range phases {
		appKB := len(p.AppHex) / 1024
		netKB := len(p.NetHex) / 1024
		fwInfo := ""
		if appKB > 0 {
			fwInfo = fmt.Sprintf(" (APP %dKB, NET %dKB)", appKB, netKB)
		}
		fmt.Printf("  %d. %-15s %s%s\n", i+1, p.Config.ID, p.Config.FullName, fwInfo)
	}

	fmt.Println()
	fmt.Println("Security:")
	if ANFPublicKey != "" {
		pk := ANFPublicKey
		if len(pk) > 20 {
			pk = pk[:20] + "..."
		}
		fmt.Printf("  Encryption: age (X25519) — %s\n", pk)
	} else {
		fmt.Println("  Encryption: (no age key)")
	}
	if IsPlatformMode() {
		fmt.Printf("  Platform:   %s\n", ANFBaseURL)
	}
}

func cleanupJLinkProcesses() {
	exec.Command("pkill", "-9", "-f", "nrfjprog").Run()
	exec.Command("pkill", "-9", "-f", "jlinkarm").Run()
	exec.Command("pkill", "-9", "-f", "JLinkGUIServer").Run()
	time.Sleep(2 * time.Second)
	exec.Command("nrfjprog", "--memrd", "0x00FF8200", "--n", "4").Run()
	time.Sleep(1 * time.Second)
}

func formatPipelineDuration(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%.1fs", d.Seconds())
	}
	m := int(d.Minutes())
	s := d.Seconds() - float64(m*60)
	return fmt.Sprintf("%dm%.0fs", m, s)
}

func printMultiUsage(binaryName string, phases []PhaseDefinition) {
	phaseNames := make([]string, len(phases))
	for i, p := range phases {
		phaseNames[i] = p.Config.Name
	}
	pipelineStr := strings.Join(phaseNames, " → ")

	sid := StationID
	if sid == "" {
		sid = "(NOT SET)"
	}

	fmt.Printf(`%s — Omi CV1 Manufacturing Station
Station: %s | Version: %s

One binary. All phases. Plug in a board and go.

Usage:
  %s <phase> <command> [options]    Run a single phase
  %s pipeline [options]             Run full pipeline: %s
  %s doctor                         Check all prerequisites
  %s describe                       Show all embedded firmware
  %s info                           Station identity + security config
  %s version                        Print version
  %s help                           Print this help

Phases:
`, binaryName, sid, VersionString(),
		binaryName, binaryName, pipelineStr,
		binaryName, binaryName, binaryName, binaryName, binaryName)

	for _, p := range phases {
		fmt.Printf("  %-15s %s\n", p.Config.ID, p.Config.FullName)
	}

	fmt.Printf(`
Phase commands:
  flash       Flash phase firmware to device
  run         Full pipeline: flash → test → encrypt → upload
  upload      Upload encrypted results
  describe    Show phase firmware details
  doctor      Check phase prerequisites

Examples:
  %s pipeline                      # Full manufacturing run
  %s provision run                 # Just provision a device
  %s fct run                       # FCT flash + test + upload
  %s flash-golden run              # Flash production firmware + upload
  %s doctor                        # Check everything is ready

Options (passed to phase commands):
  --jlink <serial>    J-Link serial (auto-detected)
  --uart <port>       UART device path (auto-detected)
  --dut-id <id>       Device identifier (default: DUT001)
  --output <dir>      Output directory (default: ./runs)
  --no-flash          Skip flash step
  --no-upload         Skip upload step
  --no-encrypt        Skip encryption
  --preserve-uicr     Preserve UICR during flash

Prerequisites:
  - nrfjprog: Nordic nRF Command Line Tools
  - python3: For provisioning phase
  - J-Link probe connected to device

Station identity, firmware, and encryption keys are burned at build time.
`, binaryName, binaryName, binaryName, binaryName, binaryName)
}
