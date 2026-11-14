package station

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

type PhaseDefinition struct {
	Config PhaseConfig
	AppHex []byte
	NetHex []byte
}

func RunMulti(binaryName string, phases []PhaseDefinition) {
	if StationOnlyFlag == "true" {
		for i := range phases {
			phases[i].Config.StationOnly = true
		}
	}

	// Initialize with first phase that has firmware (for version display)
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

	// Check if first arg is a phase name
	if p, ok := phaseMap[cmd]; ok {
		if len(args) < 1 {
			fmt.Fprintf(os.Stderr, "Usage: %s %s <command> [options]\n", binaryName, cmd)
			fmt.Fprintf(os.Stderr, "Commands: flash, run, all, upload, describe, doctor, info, version\n")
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
		fmt.Printf("%s v%s\n", binaryName, StationVersionString())
		fmt.Printf("Station: %s\n", StationVersionString())
		fmt.Printf("Firmware: %s\n", FwVersionString())
		fmt.Println()
		for _, p := range phases {
			fmt.Printf("  %-20s %s\n", p.Config.ID, p.Config.FullName)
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
	case "all":
		if phase.Hooks.CustomAll != nil {
			ctx := &RunContext{Phase: phase}
			if err := phase.Hooks.CustomAll(ctx); err != nil {
				fmt.Fprintf(os.Stderr, "all: %v\n", err)
				os.Exit(1)
			}
		} else {
			if err := CmdAll(args); err != nil {
				fmt.Fprintf(os.Stderr, "all: %v\n", err)
				os.Exit(1)
			}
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
		fmt.Printf("Firmware: %s\n", FwVersionString())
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
}

func runPipeline(binaryName string, phases []PhaseDefinition, args []string) {
	if err := ValidateStation(); err != nil {
		fmt.Fprintf(os.Stderr, "pipeline: %v\n", err)
		os.Exit(1)
	}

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

	var results []pipelineResult
	allPass := true

	for i, p := range phases {
		if i > 0 {
			cleanupJLinkProcesses()
		}

		activatePhase(p)

		phaseStart := time.Now()
		fmt.Printf("[%d/%d] %s\n", i+1, len(phases), p.Config.Name)
		fmt.Println(strings.Repeat("-", 40))

		// Determine the command: phases with CustomAll use "all", provision uses "run"
		phaseCmd := "all"
		if p.Config.ID == "provision" {
			phaseCmd = "run"
		}

		// Build args for the phase
		phaseArgs := append([]string{phaseCmd}, args...)

		// Temporarily set os.Args for the phase dispatch
		origArgs := os.Args
		os.Args = append([]string{binaryName, p.Config.ID}, phaseArgs...)

		var phaseErr error
		if phaseCmd == "all" && p.Config.Hooks.CustomAll != nil {
			ctx := &RunContext{Phase: p.Config}
			phaseErr = p.Config.Hooks.CustomAll(ctx)
		} else if phaseCmd == "all" {
			phaseErr = CmdAll(args)
		} else {
			phaseErr = CmdRun(args)
		}

		os.Args = origArgs

		dur := time.Since(phaseStart)
		r := pipelineResult{
			Name:     p.Config.Name,
			Phase:    p.Config.ID,
			Duration: dur.Seconds(),
		}

		if phaseErr != nil {
			r.Verdict = "FAIL"
			r.Error = phaseErr.Error()
			allPass = false
		} else {
			r.Verdict = "PASS"
		}

		results = append(results, r)
		fmt.Println()

		if phaseErr != nil {
			fmt.Printf("  %s FAILED — stopping pipeline.\n\n", p.Config.Name)
			break
		}
	}

	elapsed := time.Since(start)

	fmt.Println(strings.Repeat("=", 60))
	fmt.Println("  Manufacturing Pipeline Summary")
	fmt.Println(strings.Repeat("=", 60))

	passed, failed := 0, 0
	for _, r := range results {
		icon := "P"
		if r.Verdict != "PASS" {
			icon = "F"
			failed++
		} else {
			passed++
		}
		fmt.Printf("  [%s] %-20s %s  (%.1fs)\n", icon, r.Name, r.Verdict, r.Duration)
	}

	fmt.Println(strings.Repeat("-", 60))
	verdict := "PASS"
	if !allPass {
		verdict = "FAIL"
	}
	fmt.Printf("  Overall: %s  (%s)\n", verdict, formatPipelineDuration(elapsed))
	fmt.Println(strings.Repeat("=", 60))

	uploadPipelineReport(results, verdict, passed, failed, elapsed)

	if !allPass {
		os.Exit(1)
	}
}

func uploadPipelineReport(phasesResult []pipelineResult, verdict string, passed, failed int, elapsed time.Duration) {
	if UploadURL == "" || AgePublicKey == "" {
		return
	}

	now := time.Now().UTC()
	tsStr := now.Format("20060102-150405")

	jlinkSerial, _ := DetectJLink()
	deviceID := "UNKNOWN"
	if jlinkSerial != "" {
		if uid := ReadChipUID(jlinkSerial); uid != "" {
			deviceID = uid
		}
		if serial := ReadUICRSerial(jlinkSerial); serial != "" {
			deviceID = serial
		}
	}

	runName := fmt.Sprintf("MFG-%s_%s", strings.ToUpper(strings.ReplaceAll(deviceID, " ", "-")), tsStr)
	runDir := fmt.Sprintf("runs/%s", runName)
	os.MkdirAll(runDir, 0755)

	gates := map[string]Gate{}
	for _, r := range phasesResult {
		gates[r.Phase] = Gate{Verdict: r.Verdict}
	}

	resultsData := map[string]interface{}{
		"phases": phasesResult,
		"summary": map[string]interface{}{
			"total":   passed + failed,
			"passed":  passed,
			"failed":  failed,
			"skipped": 0,
			"verdict": verdict,
		},
	}
	resultsJSON, _ := json.MarshalIndent(resultsData, "", "  ")
	os.WriteFile(runDir+"/manufacturing_results.json", resultsJSON, 0644)

	manifest := RunManifest{
		RunID:       runName,
		Timestamp:   now.Format(time.RFC3339),
		ProgramID:   ProgramID,
		Stage:       "manufacturing",
		Purpose:     "Manufacturing pipeline — single binary",
		DeviceID:    deviceID,
		Board:       "Omi CV1",
		Firmware:    FwVersionString(),
		Host:        StationID,
		Operator:    StationOperator,
		Location:    StationLocation,
		PartNumber:  "OMI-CV1-NRF5340",
		ProductName: FirstNonEmpty(ProductName, "Omi CV1 Wearable"),
		ProgramVer:  ProgramVersionString(),
		StationVer:  StationVersionString(),
		Overall:     verdict,
		Passed:      passed,
		Failed:      failed,
		Total:       passed + failed,
		ElapsedS:    elapsed.Seconds(),
		Gates:       gates,
	}
	manifestJSON, _ := json.MarshalIndent(manifest, "", "  ")
	os.WriteFile(runDir+"/manifest.json", manifestJSON, 0644)

	fmt.Printf("\n  Report: %s\n", runDir)

	agePath, err := EncryptRunDir(runDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "  WARNING: encrypt failed: %v\n", err)
		return
	}
	os.RemoveAll(runDir)

	if err := UploadFile(agePath, UploadURL, AuthToken); err != nil {
		fmt.Fprintf(os.Stderr, "  WARNING: upload failed: %v\n", err)
	}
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
		fmt.Printf("  Built:    %s\n", bm.BuildTime)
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
	if AgePublicKey != "" {
		pk := AgePublicKey
		if len(pk) > 20 {
			pk = pk[:20] + "..."
		}
		fmt.Printf("  Encryption: age (X25519) — %s\n", pk)
	} else {
		fmt.Println("  Encryption: (no age key)")
	}
	if UploadURL != "" {
		fmt.Printf("  Upload URL: %s\n", UploadURL)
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
Station: %s | Firmware: %s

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
`, binaryName, sid, FwVersionString(),
		binaryName, binaryName, pipelineStr,
		binaryName, binaryName, binaryName, binaryName, binaryName)

	for _, p := range phases {
		fmt.Printf("  %-15s %s\n", p.Config.ID, p.Config.FullName)
	}

	fmt.Printf(`
Phase commands:
  flash       Flash phase firmware to device
  run         Run phase tests
  all         Full phase pipeline: flash → run → encrypt → upload
  upload      Upload encrypted results
  describe    Show phase firmware details
  doctor      Check phase prerequisites

Examples:
  %s pipeline                      # Full manufacturing run
  %s provision run                 # Just provision a device
  %s fct all                       # FCT flash + test + upload
  %s flash-golden all              # Flash production firmware + upload
  %s doctor                        # Check everything is ready

Options (passed to phase commands):
  --jlink <serial>    J-Link serial (auto-detected)
  --uart <port>       UART device path (auto-detected)
  --dut-id <id>       Device identifier (default: DUT001)
  --output <dir>      Output directory (default: ./runs)
  --no-upload         Skip upload step

Prerequisites:
  - nrfjprog: Nordic nRF Command Line Tools
  - python3: For provisioning phase
  - J-Link probe connected to device

Station identity, firmware, and encryption keys are burned at build time.
`, binaryName, binaryName, binaryName, binaryName, binaryName)
}
