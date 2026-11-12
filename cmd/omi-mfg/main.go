package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"omi-test-station/station"
)

var Version = "1.0.0"

type PhaseSpec struct {
	Name   string
	Binary string
	Cmd    string
}

var mfgPhases = []PhaseSpec{
	{Name: "Provision", Binary: "omi-provision", Cmd: "run"},
	{Name: "FCT", Binary: "omi-fct", Cmd: "all"},
	{Name: "Flash Golden", Binary: "omi-flash-golden", Cmd: "all"},
}

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(2)
	}

	cmd := os.Args[1]
	args := os.Args[2:]

	switch cmd {
	case "all":
		os.Exit(cmdAll(args))
	case "provision":
		os.Exit(runSinglePhase(mfgPhases[0], args))
	case "fct":
		os.Exit(runSinglePhase(mfgPhases[1], args))
	case "flash-golden":
		os.Exit(runSinglePhase(mfgPhases[2], args))
	case "describe":
		os.Exit(cmdDescribe(args))
	case "doctor":
		os.Exit(cmdDoctor(args))
	case "version":
		fmt.Printf("omi-mfg v%s\n", Version)
		printPhaseVersions()
	case "help", "-h", "--help":
		printUsage()
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n\n", cmd)
		printUsage()
		os.Exit(2)
	}
}

type PhaseResult struct {
	Name     string        `json:"name"`
	Binary   string        `json:"binary"`
	Version  string        `json:"version,omitempty"`
	Verdict  string        `json:"verdict"`
	ExitCode int           `json:"exit_code"`
	Duration float64       `json:"duration_s"`
	Error    string        `json:"error,omitempty"`
}

func cmdAll(args []string) int {
	binDir := findBinDir()

	missing := checkBinaries(binDir)
	if len(missing) > 0 {
		fmt.Fprintf(os.Stderr, "ERROR: missing phase binaries in %s:\n", binDir)
		for _, m := range missing {
			fmt.Fprintf(os.Stderr, "  - %s\n", m)
		}
		fmt.Fprintf(os.Stderr, "\nRun 'omi-mfg doctor' to check setup.\n")
		return 1
	}

	start := time.Now()
	fmt.Println(strings.Repeat("=", 60))
	fmt.Println("  omi-mfg — Omi CV1 Manufacturing Pipeline")
	fmt.Printf("  Phases: Provision → FCT → Flash Golden\n")
	fmt.Println(strings.Repeat("=", 60))
	fmt.Println()

	var results []PhaseResult
	allPass := true
	passed, failed := 0, 0

	for i, phase := range mfgPhases {
		if i > 0 {
			cleanupJLink()
		}
		phaseStart := time.Now()
		fmt.Printf("[%d/%d] %s\n", i+1, len(mfgPhases), phase.Name)
		fmt.Println(strings.Repeat("-", 40))

		binPath := filepath.Join(binDir, phase.Binary)
		phaseArgs := []string{phase.Cmd}
		phaseArgs = append(phaseArgs, args...)

		result := runBinary(binPath, phaseArgs)
		dur := time.Since(phaseStart)

		r := PhaseResult{
			Name:     phase.Name,
			Binary:   phase.Binary,
			Version:  getBinaryVersion(binPath),
			ExitCode: result.ExitCode,
			Duration: dur.Seconds(),
		}

		phaseFailed := result.ExitCode != 0 || result.DetectedFail
		if phaseFailed {
			r.Verdict = "FAIL"
			if result.ExitCode != 0 {
				r.Error = fmt.Sprintf("exit code %d", result.ExitCode)
			} else {
				r.Error = "test failures detected in output"
			}
			allPass = false
			failed++
		} else {
			r.Verdict = "PASS"
			passed++
		}

		results = append(results, r)
		fmt.Println()

		if phaseFailed {
			fmt.Printf("  %s FAILED — stopping pipeline.\n\n", phase.Name)
			break
		}
	}

	elapsed := time.Since(start)

	fmt.Println(strings.Repeat("=", 60))
	fmt.Println("  Manufacturing Pipeline Summary")
	fmt.Println(strings.Repeat("=", 60))
	for _, r := range results {
		icon := "✓"
		if r.Verdict != "PASS" {
			icon = "✗"
		}
		fmt.Printf("  %s %-20s %s  (%.1fs)\n", icon, r.Name, r.Verdict, r.Duration)
	}
	fmt.Println(strings.Repeat("-", 60))
	verdict := "PASS"
	if !allPass {
		verdict = "FAIL"
	}
	fmt.Printf("  Overall: %s  (%s)\n", verdict, formatDuration(elapsed))
	fmt.Println(strings.Repeat("=", 60))

	uploadMfgReport(results, verdict, passed, failed, elapsed, start)

	if !allPass {
		return 1
	}
	return 0
}

func uploadMfgReport(phases []PhaseResult, verdict string, passed, failed int, elapsed time.Duration, startTime time.Time) {
	if station.UploadURL == "" {
		return
	}
	if station.AgePublicKey == "" {
		fmt.Println("\n  Manufacturing report NOT uploaded — AGE key not embedded.")
		fmt.Println("  Build omi-mfg through the platform to enable encrypted uploads.")
		return
	}

	now := time.Now().UTC()
	tsStr := now.Format("20060102-150405")

	jlinkSerial, _ := station.DetectJLink()
	deviceID := "UNKNOWN"
	if jlinkSerial != "" {
		uid := station.ReadChipUID(jlinkSerial)
		if uid != "" {
			deviceID = uid
		}
		serial := station.ReadUICRSerial(jlinkSerial)
		if serial != "" {
			deviceID = serial
		}
	}

	runName := fmt.Sprintf("MFG-%s_%s", strings.ToUpper(strings.ReplaceAll(deviceID, " ", "-")), tsStr)
	runDir := filepath.Join("runs", runName)
	os.MkdirAll(runDir, 0755)

	testResults := make([]map[string]interface{}, 0, len(phases))
	for _, p := range phases {
		tr := map[string]interface{}{
			"name":     fmt.Sprintf("mfg_%s", strings.ToLower(strings.ReplaceAll(p.Name, " ", "_"))),
			"verdict":  p.Verdict,
			"measured": p.Duration,
			"units":    "s",
		}
		if p.Error != "" {
			tr["error"] = p.Error
		}
		testResults = append(testResults, tr)
	}

	resultsData := map[string]interface{}{
		"phases":    phases,
		"tests":     testResults,
		"summary": map[string]interface{}{
			"total":   passed + failed,
			"passed":  passed,
			"failed":  failed,
			"skipped": 0,
			"verdict": verdict,
		},
	}
	resultsJSON, _ := json.MarshalIndent(resultsData, "", "  ")
	os.WriteFile(filepath.Join(runDir, "manufacturing_results.json"), resultsJSON, 0644)

	manifest := station.RunManifest{
		RunID:          runName,
		Timestamp:      now.Format(time.RFC3339),
		ProgramID:      station.ProgramID,
		Stage:          "manufacturing",
		Purpose:        "Manufacturing pipeline — Provision + FCT + Flash Golden",
		DeviceID:       deviceID,
		Board:          "Omi CV1",
		Firmware:       station.FwVersionString(),
		Host:           station.StationID,
		Operator:       station.StationOperator,
		Location:       station.StationLocation,
		PartNumber:     "OMI-CV1-NRF5340",
		ProductName:    "Omi CV1 Wearable",
		ReleaseVersion: station.ReleaseVersionString(),
		ReleaseID:      station.ReleaseIDString(),
		ProgramVer:     "omi-mfg v" + Version,
		StationVer:     station.StationVersionString(),
		Overall:        verdict,
		Passed:         passed,
		Failed:         failed,
		Skipped:        0,
		Total:          passed + failed,
		ElapsedS:       elapsed.Seconds(),
		Gates: map[string]station.Gate{
			"provision":    {Verdict: phaseVerdict(phases, "Provision")},
			"fct":          {Verdict: phaseVerdict(phases, "FCT")},
			"flash-golden": {Verdict: phaseVerdict(phases, "Flash Golden")},
		},
	}
	manifestJSON, _ := json.MarshalIndent(manifest, "", "  ")
	os.WriteFile(filepath.Join(runDir, "manifest.json"), manifestJSON, 0644)

	fmt.Printf("\n  Report: %s\n", runDir)

	agePath, err := station.EncryptRunDir(runDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "  WARNING: encrypt failed: %v\n", err)
		return
	}

	if err := station.UploadFile(agePath, station.UploadURL, station.AuthToken); err != nil {
		fmt.Fprintf(os.Stderr, "  WARNING: upload failed: %v\n", err)
	}
}

func phaseVerdict(phases []PhaseResult, name string) string {
	for _, p := range phases {
		if p.Name == name {
			return p.Verdict
		}
	}
	return ""
}

func runSinglePhase(phase PhaseSpec, args []string) int {
	binDir := findBinDir()
	binPath := filepath.Join(binDir, phase.Binary)
	if _, err := os.Stat(binPath); err != nil {
		fmt.Fprintf(os.Stderr, "ERROR: %s not found at %s\n", phase.Binary, binPath)
		return 1
	}

	phaseArgs := []string{phase.Cmd}
	phaseArgs = append(phaseArgs, args...)

	result := runBinary(binPath, phaseArgs)
	if result.ExitCode != 0 {
		return result.ExitCode
	}
	if result.DetectedFail {
		return 1
	}
	return 0
}

func cmdDoctor(args []string) int {
	binDir := findBinDir()

	fmt.Println(strings.Repeat("=", 60))
	fmt.Println("  omi-mfg doctor — Manufacturing Pipeline Health Check")
	fmt.Println(strings.Repeat("=", 60))
	fmt.Printf("\n  Binary directory: %s\n\n", binDir)

	// Self-check: version + checksum
	fmt.Printf("  omi-mfg v%s\n", Version)
	if exe, err := os.Executable(); err == nil {
		if exe, err = filepath.EvalSymlinks(exe); err == nil {
			if data, err := os.ReadFile(exe); err == nil {
				hash := fmt.Sprintf("%x", sha256.Sum256(data))
				fmt.Printf("  checksum: sha256:%s\n", hash)
			}
		}
	}

	anyFail := false

	for i, phase := range mfgPhases {
		fmt.Printf("\n%s\n", strings.Repeat("-", 60))
		fmt.Printf("  [%d/%d] %s (%s)\n", i+1, len(mfgPhases), phase.Name, phase.Binary)
		fmt.Printf("%s\n\n", strings.Repeat("-", 60))

		binPath := filepath.Join(binDir, phase.Binary)
		if _, err := os.Stat(binPath); err != nil {
			fmt.Printf("  [FAIL] %s — binary not found at %s\n", phase.Binary, binPath)
			anyFail = true
			continue
		}

		// Checksum
		if data, err := os.ReadFile(binPath); err == nil {
			hash := fmt.Sprintf("%x", sha256.Sum256(data))
			fmt.Printf("  checksum: sha256:%s\n\n", hash)
		}

		// Run the sub-program's own doctor command
		cmd := exec.Command(binPath, "doctor")
		cmd.Dir = filepath.Dir(binPath)
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			anyFail = true
		}
	}

	fmt.Printf("\n%s\n", strings.Repeat("=", 60))
	if anyFail {
		fmt.Println("  Some sub-program checks failed — fix issues above.")
		fmt.Println(strings.Repeat("=", 60))
		return 1
	}
	fmt.Println("  All sub-programs healthy — ready to manufacture!")
	fmt.Println(strings.Repeat("=", 60))
	return 0
}

func cmdDescribe(args []string) int {
	binDir := findBinDir()

	fmt.Println(strings.Repeat("=", 60))
	fmt.Println("  omi-mfg describe — Manufacturing Package Contents")
	fmt.Println(strings.Repeat("=", 60))

	fmt.Printf("\n  omi-mfg v%s\n", Version)
	if exe, err := os.Executable(); err == nil {
		if exe, err = filepath.EvalSymlinks(exe); err == nil {
			if data, err := os.ReadFile(exe); err == nil {
				hash := fmt.Sprintf("%x", sha256.Sum256(data))
				fmt.Printf("  SHA256: %s\n", hash)
				fmt.Printf("  Size:   %.1f KB\n", float64(len(data))/1024)
			}
		}
	}
	fmt.Printf("  Binary dir: %s\n", binDir)

	for i, phase := range mfgPhases {
		fmt.Printf("\n%s\n", strings.Repeat("-", 60))
		fmt.Printf("  [%d/%d] %s (%s)\n", i+1, len(mfgPhases), phase.Name, phase.Binary)
		fmt.Printf("%s\n\n", strings.Repeat("-", 60))

		binPath := filepath.Join(binDir, phase.Binary)
		if _, err := os.Stat(binPath); err != nil {
			fmt.Printf("  [MISSING] %s not found\n", phase.Binary)
			continue
		}

		if data, err := os.ReadFile(binPath); err == nil {
			hash := fmt.Sprintf("%x", sha256.Sum256(data))
			fmt.Printf("  SHA256: %s\n", hash)
			fmt.Printf("  Size:   %.1f KB\n\n", float64(len(data))/1024)
		}

		cmd := exec.Command(binPath, "describe")
		cmd.Dir = filepath.Dir(binPath)
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		cmd.Run()
	}

	fmt.Printf("\n%s\n", strings.Repeat("=", 60))
	return 0
}

func cleanupJLink() {
	exec.Command("pkill", "-9", "-f", "nrfjprog").Run()
	exec.Command("pkill", "-9", "-f", "jlinkarm").Run()
	exec.Command("pkill", "-9", "-f", "JLinkGUIServer").Run()
	time.Sleep(2 * time.Second)
	// Read UICR to establish a fresh J-Link connection.
	// A --reset would leave a firmware-less device (post-provision) in
	// a bad state, causing UART timeouts in the next phase.
	exec.Command("nrfjprog", "--memrd", "0x00FF8200", "--n", "4").Run()
	time.Sleep(1 * time.Second)
}

type RunResult struct {
	ExitCode     int
	DetectedFail bool
}

func runBinary(binPath string, args []string) RunResult {
	cmd := exec.Command(binPath, args...)
	cmd.Dir = filepath.Dir(binPath)
	cmd.Env = append(os.Environ(), "OMI_MFG_ORCHESTRATED=1")

	stdout, _ := cmd.StdoutPipe()
	cmd.Stderr = os.Stderr

	if err := cmd.Start(); err != nil {
		fmt.Fprintf(os.Stderr, "  failed to start %s: %v\n", filepath.Base(binPath), err)
		return RunResult{ExitCode: 1}
	}

	var result RunResult
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 1024*1024), 1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		fmt.Printf("  %s\n", line)
		if strings.Contains(line, "Overall: FAIL") {
			result.DetectedFail = true
		}
	}

	if err := cmd.Wait(); err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			result.ExitCode = exitErr.ExitCode()
		} else {
			result.ExitCode = 1
		}
	}
	return result
}

func findBinDir() string {
	exe, err := os.Executable()
	if err != nil {
		return "."
	}
	exe, err = filepath.EvalSymlinks(exe)
	if err != nil {
		return "."
	}
	return filepath.Dir(exe)
}

func checkBinaries(binDir string) []string {
	var missing []string
	for _, phase := range mfgPhases {
		binPath := filepath.Join(binDir, phase.Binary)
		if _, err := os.Stat(binPath); err != nil {
			missing = append(missing, phase.Binary)
		}
	}
	return missing
}

func getBinaryVersion(binPath string) string {
	out, err := exec.Command(binPath, "version").CombinedOutput()
	if err != nil {
		return "(unknown)"
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) > 0 {
		return strings.TrimSpace(lines[0])
	}
	return "(unknown)"
}

func printPhaseVersions() {
	binDir := findBinDir()
	fmt.Println()
	for _, phase := range mfgPhases {
		binPath := filepath.Join(binDir, phase.Binary)
		if _, err := os.Stat(binPath); err != nil {
			fmt.Printf("  %-20s (not found)\n", phase.Binary)
		} else {
			ver := getBinaryVersion(binPath)
			fmt.Printf("  %-20s %s\n", phase.Binary, ver)
		}
	}
}

func formatDuration(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%.1fs", d.Seconds())
	}
	m := int(d.Minutes())
	s := d.Seconds() - float64(m*60)
	return fmt.Sprintf("%dm%.0fs", m, s)
}

func printUsage() {
	fmt.Printf(`omi-mfg v%s — Omi CV1 Manufacturing Pipeline

Runs Provision → FCT → Flash Golden in sequence.
One command, zero arguments. Plug in a board and go.

Usage:
  omi-mfg <command> [options]

Commands:
  all            Run full manufacturing pipeline (Provision → FCT → Flash Golden)
  provision      Run only the Provision phase
  fct            Run only the FCT phase
  flash-golden   Run only the Flash Golden phase
  describe       Show contents of all binaries (versions, checksums, firmware)
  doctor         Check all prerequisites (calls each sub-program's doctor)
  version        Print version of omi-mfg and all phase binaries
  help           Print this help

Options (passed through to sub-programs):
  --jlink <serial>  J-Link serial number (auto-detected if not set)
  --uart <port>     UART device path (auto-resolved from J-Link if not set)
  --baud <rate>     UART baud rate (default: 230400)
  --dut-id <id>     Device under test identifier (default: DUT001)
  --board <name>    Board name for reports (default: "Omi CV1")
  --output <dir>    Output directory for runs (default: ./runs)
  --timeout <sec>   Test timeout in seconds (default: 120)

The pipeline auto-detects J-Link, UART, and device serial.
Each phase uploads its results independently to the platform.
The orchestrator uploads a manufacturing summary report.
Pipeline stops on the first phase failure.
`, Version)
}
