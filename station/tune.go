package station

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/pflag"
)

type TuneStepResult struct {
	TestID   string   `json:"test_id"`
	Verdict  string   `json:"verdict"`
	Verdicts []string `json:"verdicts"`
	Runs     int      `json:"runs"`
	Pass     int      `json:"pass"`
	Fail     int      `json:"fail"`
	Skip     int      `json:"skip"`
}

type TuneReport struct {
	Phase     string           `json:"phase"`
	Runs      int              `json:"runs"`
	Timestamp string           `json:"timestamp"`
	Steps     []TuneStepResult `json:"steps"`
	RunDirs   []string         `json:"run_dirs"`
	Summary   TuneSummary      `json:"summary"`
}

type TuneSummary struct {
	TotalSteps int    `json:"total_steps"`
	Passed     int    `json:"passed"`
	Failed     int    `json:"failed"`
	Verdict    string `json:"verdict"`
}

func CmdTune(phase Phase, args []string) {
	info := phase.Info()

	fs := pflag.NewFlagSet("tune", pflag.ExitOnError)
	runs := fs.Int("runs", 10, "Number of runs")
	fs.String("programmer", "", "Programmer — jlink, jlink:<serial>")
	fs.String("ble", "", "BLE host — native, android:http, android:http:<port>")
	fs.String("speaker", "", "Speaker — native, android:adb, android:adb:<serial>")
	fs.String("camera", "", "Camera — android:http, android:http:<port>")
	fs.String("dut-id", "", "Device under test ID")
	fs.String("board", "", "Board name")
	fs.String("output", "", "Output directory")
	fs.Int("timeout", 0, "Test timeout in seconds")
	fs.Int("baud", 0, "UART baud rate")
	fs.Bool("no-flash", false, "Skip flash step")
	fs.Bool("no-encrypt", false, "Skip encryption")
	fs.Bool("no-upload", false, "Skip upload step")
	fs.Parse(args)

	if *runs < 2 {
		fmt.Fprintf(os.Stderr, "tune: --runs must be >= 2\n")
		os.Exit(1)
	}

	ctx := parseRunFlags(args)
	ctx.NoUpload = true

	if err := ctx.Instruments.OpenAll(bgCtx()); err != nil {
		fmt.Fprintf(os.Stderr, "instruments: %v\n", err)
		os.Exit(1)
	}
	defer ctx.Instruments.CloseAll()

	if err := ctx.Instruments.CheckCapabilities(info.Capabilities); err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		os.Exit(1)
	}

	if BoardRev != "" && info.ID != "provision" {
		if deviceRev := ctx.Instruments.DUTIdentifier.ReadBoardRev(); deviceRev != "" && deviceRev != BoardRev {
			fmt.Fprintf(os.Stderr, "BOARD REV MISMATCH: binary built for %q but device has %q\n", BoardRev, deviceRev)
			os.Exit(1)
		}
	}

	fmt.Printf("=== Tune: %s ×%d ===\n", info.Name, *runs)
	fmt.Printf("  Station: %s (%s)\n", StationID, StationLocation)
	fmt.Println()

	var allResults [][]TestResult
	var runDirs []string

	for i := 1; i <= *runs; i++ {
		fmt.Printf("--- Run %d/%d ---\n", i, *runs)

		result, err := phase.Run(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "  run %d error: %v\n", i, err)
		}
		if result == nil {
			fmt.Fprintf(os.Stderr, "  run %d: no results\n", i)
			continue
		}

		summary := result.Summary()
		fmt.Printf("  %dP/%dF/%dS\n\n", summary.Pass, summary.Fail, summary.Skip)

		if ctx.RunDir != "" {
			writeAndUploadResult(ctx, info, result)
			runDirs = append(runDirs, ctx.RunDir)
		}

		allResults = append(allResults, result.Results)
	}

	if len(allResults) == 0 {
		fmt.Fprintf(os.Stderr, "tune: no successful runs\n")
		os.Exit(1)
	}

	report := analyzeTuneResults(info.ID, *runs, allResults, runDirs)
	printTuneReport(report)

	tuneDir := filepath.Join(ctx.OutputDir, fmt.Sprintf("TUNE-%s-%s",
		strings.ToUpper(info.ID),
		time.Now().UTC().Format("20060102-150405")))
	os.MkdirAll(tuneDir, 0755)
	reportJSON, _ := json.MarshalIndent(report, "", "  ")
	reportPath := filepath.Join(tuneDir, "tune_report.json")
	os.WriteFile(reportPath, reportJSON, 0644)
	fmt.Printf("\nReport saved: %s\n", reportPath)
}

func analyzeTuneResults(phaseID string, totalRuns int, allResults [][]TestResult, runDirs []string) TuneReport {
	stepMap := map[string]*TuneStepResult{}
	var stepOrder []string

	for _, results := range allResults {
		for _, r := range results {
			s, exists := stepMap[r.TestID]
			if !exists {
				s = &TuneStepResult{TestID: r.TestID}
				stepMap[r.TestID] = s
				stepOrder = append(stepOrder, r.TestID)
			}
			s.Runs++
			s.Verdicts = append(s.Verdicts, r.Verdict)
			switch r.Verdict {
			case "PASS":
				s.Pass++
			case "FAIL":
				s.Fail++
			case "SKIP":
				s.Skip++
			}
		}
	}

	var steps []TuneStepResult
	passed := 0
	for _, id := range stepOrder {
		s := stepMap[id]
		consistent := true
		if len(s.Verdicts) > 0 {
			first := s.Verdicts[0]
			for _, v := range s.Verdicts[1:] {
				if v != first {
					consistent = false
					break
				}
			}
		}
		if consistent {
			s.Verdict = "PASS"
			passed++
		} else {
			s.Verdict = "FAIL"
		}
		steps = append(steps, *s)
	}

	verdict := "PASS"
	if passed < len(steps) {
		verdict = "FAIL"
	}

	return TuneReport{
		Phase:     phaseID,
		Runs:      totalRuns,
		Timestamp: time.Now().UTC().Format(time.RFC3339),
		Steps:     steps,
		RunDirs:   runDirs,
		Summary: TuneSummary{
			TotalSteps: len(steps),
			Passed:     passed,
			Failed:     len(steps) - passed,
			Verdict:    verdict,
		},
	}
}

func printTuneReport(report TuneReport) {
	fmt.Println()
	fmt.Printf("=== Tune Report: %s (%d runs) ===\n\n", strings.ToUpper(report.Phase), report.Runs)

	fmt.Printf("  %-35s %-8s %s\n", "STEP", "VERDICT", "VERDICTS")
	fmt.Printf("  %s\n", strings.Repeat("-", 70))

	for _, s := range report.Steps {
		verdictStr := s.Verdict
		detail := fmt.Sprintf("%dP/%dF/%dS", s.Pass, s.Fail, s.Skip)
		fmt.Printf("  %-35s %-8s %s\n", s.TestID, verdictStr, detail)
	}

	fmt.Println()
	fmt.Printf("  %d/%d steps PASS (consistent across all runs)\n", report.Summary.Passed, report.Summary.TotalSteps)
	if report.Summary.Failed > 0 {
		fmt.Printf("  %d steps FAIL (inconsistent verdicts)\n", report.Summary.Failed)
	}
	fmt.Printf("\n  Overall: %s\n", report.Summary.Verdict)
}
