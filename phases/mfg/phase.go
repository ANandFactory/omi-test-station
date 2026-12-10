package mfg

import (
	"context"
	"fmt"
	"strings"
	"time"

	"omi-test-station/phases/flashgolden"
	"omi-test-station/phases/provision"
	"omi-test-station/phases/system"
	"omi-test-station/station"
)

type mfgPhase struct {
	station.PhaseCtx
	steps []station.Phase
}

func New() station.Phase {
	return &mfgPhase{
		steps: []station.Phase{
			provision.New(),
			system.New(),
			flashgolden.New(),
		},
	}
}

func (p *mfgPhase) Info() station.PhaseInfo {
	return station.PhaseInfo{
		ID:       "mfg",
		Name:     "Manufacturing",
		FullName: "Omi CV1 Manufacturing Pipeline",
		Stage:    "manufacturing",
		Purpose:  "Manufacturing — Provision + System Test + Flash Golden",
		Capabilities: station.Capabilities{
			Programmer:    station.Required,
			DUTIdentifier: station.Required,
			BLE:           station.Required,
			AudioOutput:   station.Required,
			Camera:        station.Optional,
		},
	}
}

func (p *mfgPhase) Run(ctx *station.RunContext) error {
	p.PhaseCtx.Init(ctx)
	if ctx.Logger == nil {
		ctx.Logger = station.InitLogger("")
		defer station.CloseLogger()
	}
	start := time.Now()

	stepNames := make([]string, len(p.steps))
	for i, s := range p.steps {
		stepNames[i] = s.Info().Name
	}
	fmt.Println(strings.Repeat("=", 60))
	fmt.Printf("  Phases: %s\n", strings.Join(stepNames, " -> "))
	fmt.Println(strings.Repeat("=", 60))
	fmt.Println()

	var runs []station.PhaseRunResult
	allPass := true
	failedAt := -1

	for i, step := range p.steps {
		info := step.Info()

		if i > 0 {
			tdStart := time.Now()
			ctx.Instruments.PhaseTeardown(context.Background())
			tdDur := time.Since(tdStart)
			prevName := p.steps[i-1].Info().Name
			ctx.PipelineExtra = append(ctx.PipelineExtra, station.TestResult{
				TestID:     fmt.Sprintf("transition_%s_to_%s", p.steps[i-1].Info().ID, info.ID),
				Verdict:    "PASS",
				Detail:     fmt.Sprintf("Instrument transition: %s → %s", prevName, info.Name),
				Phase:      "Setup",
				Group:      "Setup > Transitions",
				StartMs:    tdStart.UnixMilli(),
				EndMs:      time.Now().UnixMilli(),
				DurationMs: int(tdDur.Milliseconds()),
			})
		}

		if err := ctx.Instruments.CheckCapabilities(info.Capabilities); err != nil {
			fmt.Printf("  %s: %v -- stopping pipeline.\n\n", info.Name, err)
			allPass = false
			failedAt = i
			runs = append(runs, station.PhaseRunResult{Phase: step, Error: err})
			break
		}

		stepStart := time.Now()
		fmt.Printf("[%d/%d] %s\n", i+1, len(p.steps), info.Name)
		fmt.Println(strings.Repeat("-", 40))

		sctx := &station.RunContext{
			ProbeSerial: ctx.ProbeSerial, UARTPort: ctx.UARTPort,
			Baud: ctx.Baud, Timeout: ctx.Timeout,
			DutID: ctx.DutID, Board: ctx.Board, OutputDir: ctx.OutputDir,
			NoFlash: ctx.NoFlash, NoUpload: true, NoEncrypt: true,
			PreserveState:    ctx.PreserveState,
			PipelineChipUID:  ctx.PipelineChipUID,
			PipelineSerial:   ctx.PipelineSerial,
			PipelineBoardRev: ctx.PipelineBoardRev,
			FWVersion:        ctx.FWVersion, ServerURL: ctx.ServerURL,
			Pipeline: true, Verbose: ctx.Verbose,
			Meta:        station.CopyMeta(ctx.Meta),
			Instruments: ctx.Instruments,
			Logger:      ctx.Logger,
		}

		err := step.Run(sctx)
		dur := time.Since(stepStart)

		if info.ID == "provision" && err == nil && step.Verdict() == "PASS" {
			meta := step.TestMeta()
			if uid, ok := meta["chip_uid"]; ok && uid != "" {
				ctx.PipelineChipUID = uid
			}
			if sn, ok := meta["provision_serial"]; ok && sn != "" {
				ctx.PipelineSerial = sn
			}
			if rev, ok := meta["board_rev"]; ok && rev != "" {
				ctx.PipelineBoardRev = rev
			}
			if tc, ok := meta["tracking_code"]; ok && tc != "" {
				ctx.Meta["tracking_code"] = tc
			}
		}

		run := station.PhaseRunResult{Phase: step, Duration: dur, Error: err}
		runs = append(runs, run)

		if err != nil || step.Verdict() == "FAIL" {
			allPass = false
			if failedAt < 0 {
				failedAt = i
			}
			if err != nil {
				fmt.Printf("  %s ERROR: %v\n", info.Name, err)
			}
			if ctx.ContinueOnFail {
				fmt.Printf("  %s FAILED -- continuing (--continue-on-fail).\n\n", info.Name)
			} else {
				fmt.Printf("  %s FAILED -- stopping pipeline.\n\n", info.Name)
				break
			}
		}
		fmt.Println()
	}

	if failedAt >= 0 && !ctx.ContinueOnFail {
		failedName := p.steps[failedAt].Info().Name
		for j := failedAt + 1; j < len(p.steps); j++ {
			runs = append(runs, station.PhaseRunResult{
				Phase: p.steps[j],
				Error: fmt.Errorf("Skipped -- %s failed", failedName),
			})
		}
	}

	elapsed := time.Since(start)
	verdict := "PASS"
	if !allPass {
		verdict = "FAIL"
	}

	totalP, totalF, totalS := 0, 0, 0
	for _, r := range runs {
		s := r.Phase.Summary()
		totalP += s.Pass
		totalF += s.Fail
		totalS += s.Skip
	}

	station.PrintVerdictBanner("Manufacturing", verdict, totalP, totalF, totalS,
		formatDuration(elapsed))

	station.PrintPhaseSummaryTable(runs)
	for _, r := range runs {
		info := r.Phase.Info()
		rv := "SKIP"
		if len(r.Phase.TestResults()) > 0 {
			rv = r.Phase.Verdict()
		}
		dur := r.Duration.Seconds()
		sym, col := "✓", "\033[92m"
		if rv == "FAIL" {
			sym, col = "✗", "\033[91m"
		} else if rv == "SKIP" {
			sym, col = "—", "\033[93m"
		}
		fmt.Printf("  %s%s\033[0m %-20s %-4s  (%.1fs)\n", col, sym, info.Name, rv, dur)
	}
	fmt.Println()

	if ctx.Instruments.QRCode != nil {
		if tc := ctx.Meta["tracking_code"]; tc != "" {
			ctx.Instruments.QRCode.Print(tc)
		}
	}

	var reportURL string
	ctx.RunDir, reportURL = station.SavePipelineReport(runs, ctx, verdict, elapsed)

	stationTest := station.SetupResult("station_validate", "PASS",
		fmt.Sprintf("Station %s (%s) -- %s", station.StationID, station.StationLocation, station.StationOperator), 0)
	stationTest.Phase = "Setup"
	stationTest.Group = "Setup > Setup"
	p.Results = append(p.Results, stationTest)

	for _, r := range runs {
		results := r.Phase.TestResults()
		if len(results) == 0 {
			detail := "skipped"
			if r.Error != nil {
				detail = r.Error.Error()
			}
			info := r.Phase.Info()
			p.Results = append(p.Results, station.TestResult{
				TestID: info.ID + "_skipped", Verdict: "SKIP",
				Phase: info.Name, Group: info.Name + " > Tests",
				Detail: detail,
			})
			continue
		}
		p.Results = append(p.Results, results...)
	}

	mergeTest := station.TeardownResult("results_merge", "PASS",
		fmt.Sprintf("%d tests from %d phases merged", totalP+totalF+totalS, len(runs)), 0)
	mergeTest.Phase = "Teardown"
	mergeTest.Group = "Teardown > Teardown"
	p.Results = append(p.Results, mergeTest)

	if reportURL != "" {
		fmt.Printf("\nRun dir: %s\n", ctx.RunDir)
		fmt.Printf("Report:  %s\n\n", reportURL)
	}

	if !allPass {
		return fmt.Errorf("manufacturing: %d tests failed", totalF)
	}
	return nil
}

func (p *mfgPhase) Doctor() {
	for i, step := range p.steps {
		info := step.Info()
		fmt.Printf("\n[%d/%d] %s (%s)\n", i+1, len(p.steps), info.Name, info.ID)
		fmt.Println(strings.Repeat("-", 40))
		step.Doctor()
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
