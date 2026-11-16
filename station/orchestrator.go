package station

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func bgCtx() context.Context { return context.Background() }

func RunSingle(phase Phase) {
	info := phase.Info()
	ValidatePlatformVars()

	Init(PhaseConfig{
		ID: info.ID, Name: info.Name, FullName: info.FullName,
		Stage: info.Stage, Purpose: info.Purpose, BinaryName: info.BinaryName,
	}, info.AppHex, info.NetHex)
	RegisterPhaseForDescribe(phase)

	if len(info.GoldenJSON) > 0 {
		if err := VerifyGoldenManifest(info.GoldenJSON, info.AppHex, info.NetHex); err != nil {
			fmt.Fprintf(os.Stderr, "GOLDEN INTEGRITY ERROR: %v\n", err)
			os.Exit(99)
		}
	}

	if err := VerifyEmbeddedAssets(); err != nil {
		fmt.Fprintf(os.Stderr, "INTEGRITY ERROR: %v\n", err)
		os.Exit(99)
	}

	if len(os.Args) < 2 {
		printSingleUsage(info)
		os.Exit(2)
	}

	cmd := os.Args[1]
	args := os.Args[2:]

	switch cmd {
	case "flash":
		if err := CmdFlash(args); err != nil {
			fmt.Fprintf(os.Stderr, "flash: %v\n", err)
			os.Exit(1)
		}
	case "run":
		ctx := parseRunFlags(args)
		if err := ctx.Instruments.OpenAll(bgCtx()); err != nil {
			fmt.Fprintf(os.Stderr, "instruments: %v\n", err)
			os.Exit(1)
		}
		defer ctx.Instruments.CloseAll()
		if err := ctx.Instruments.CheckCapabilities(info.Capabilities); err != nil {
			fmt.Fprintf(os.Stderr, "%v\n", err)
			os.Exit(1)
		}
		result, err := phase.Run(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "run: %v\n", err)
		}
		if result != nil {
			writeAndUploadResult(ctx, info, result)
		}
		if err != nil {
			os.Exit(1)
		}
	case "upload":
		if err := CmdUpload(args); err != nil {
			fmt.Fprintf(os.Stderr, "upload: %v\n", err)
			os.Exit(1)
		}
	case "transcribe":
		if err := CmdTranscribe(args); err != nil {
			fmt.Fprintf(os.Stderr, "transcribe: %v\n", err)
			os.Exit(1)
		}
	case "play-audio":
		if err := CmdPlayAudio(args); err != nil {
			fmt.Fprintf(os.Stderr, "play-audio: %v\n", err)
			os.Exit(1)
		}
	case "stop-audio":
		if err := CmdStopAudio(); err != nil {
			fmt.Fprintf(os.Stderr, "stop-audio: %v\n", err)
			os.Exit(1)
		}
	case "led-analyze":
		if err := CmdLEDAnalyze(args); err != nil {
			fmt.Fprintf(os.Stderr, "led-analyze: %v\n", err)
			os.Exit(1)
		}
	case "calibrate":
		if err := CmdCalibrate(args); err != nil {
			fmt.Fprintf(os.Stderr, "align: %v\n", err)
			os.Exit(1)
		}
	case "ports":
		if err := CmdPorts(); err != nil {
			fmt.Fprintf(os.Stderr, "ports: %v\n", err)
			os.Exit(1)
		}
	case "describe":
		CmdDescribe()
	case "doctor":
		CmdDoctor()
		phase.Doctor()
	case "info":
		PrintInfo()
	case "version":
		fmt.Printf("Program:  %s\n", ProgramVersionString())
		fmt.Printf("Station:  %s\n", StationVersionString())
	case "guide":
		CmdGuide()
	case "help", "-h", "--help":
		printSingleUsage(info)
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n\n", cmd)
		printSingleUsage(info)
		os.Exit(2)
	}
}

func RunMultiV2(binaryName string, phases []Phase) {
	ValidatePlatformVars()

	// Initialize with first phase
	if len(phases) > 0 {
		first := phases[0].Info()
		Init(PhaseConfig{
			ID: first.ID, Name: first.Name, FullName: first.FullName,
			Stage: first.Stage, BinaryName: binaryName,
		}, first.AppHex, first.NetHex)
		RegisterAllPhasesForDescribe(phases)
	}

	if len(os.Args) < 2 {
		printMultiUsageV2(binaryName, phases)
		os.Exit(2)
	}

	phaseMap := make(map[string]Phase)
	for _, p := range phases {
		phaseMap[p.Info().ID] = p
	}

	cmd := os.Args[1]
	args := os.Args[2:]

	if p, ok := phaseMap[cmd]; ok {
		if len(args) < 1 {
			fmt.Fprintf(os.Stderr, "Usage: %s %s <command> [options]\n", binaryName, cmd)
			fmt.Fprintf(os.Stderr, "Commands: flash, run, upload, describe, doctor, info, version\n")
			os.Exit(2)
		}
		info := p.Info()
		if len(info.AppHex) > 0 {
			Init(PhaseConfig{
				ID: info.ID, Name: info.Name, FullName: info.FullName,
				Stage: info.Stage, BinaryName: binaryName,
			}, info.AppHex, info.NetHex)
		}

		subcmd := args[0]
		switch subcmd {
		case "run":
			ctx := parseRunFlags(args[1:])
			if err := ctx.Instruments.OpenAll(bgCtx()); err != nil {
				fmt.Fprintf(os.Stderr, "instruments: %v\n", err)
				os.Exit(1)
			}
			defer ctx.Instruments.CloseAll()
			if err := ctx.Instruments.CheckCapabilities(info.Capabilities); err != nil {
				fmt.Fprintf(os.Stderr, "%v\n", err)
				os.Exit(1)
			}
			result, err := p.Run(ctx)
			if err != nil {
				fmt.Fprintf(os.Stderr, "run: %v\n", err)
			}
			if result != nil {
				writeAndUploadResult(ctx, info, result)
			}
			if err != nil {
				os.Exit(1)
			}
		case "flash":
			if err := CmdFlash(args[1:]); err != nil {
				fmt.Fprintf(os.Stderr, "flash: %v\n", err)
				os.Exit(1)
			}
		case "upload":
			if err := CmdUpload(args[1:]); err != nil {
				fmt.Fprintf(os.Stderr, "upload: %v\n", err)
				os.Exit(1)
			}
		case "describe":
			CmdDescribe()
		case "doctor":
			CmdDoctor()
			p.Doctor()
		case "info":
			PrintInfo()
		case "version":
			fmt.Printf("Program:  %s\n", ProgramVersionString())
			fmt.Printf("Station:  %s\n", StationVersionString())
		default:
			fmt.Fprintf(os.Stderr, "unknown phase command: %s\n", subcmd)
			os.Exit(2)
		}
		return
	}

	switch cmd {
	case "run":
		runPipelineV2(binaryName, phases, args)
	case "doctor":
		for i, p := range phases {
			info := p.Info()
			fmt.Printf("\n[%d/%d] %s (%s)\n", i+1, len(phases), info.Name, info.ID)
			fmt.Println(strings.Repeat("-", 40))
			p.Doctor()
		}
	case "describe":
		for i, p := range phases {
			info := p.Info()
			fmt.Printf("\n[%d/%d] %s (%s)\n", i+1, len(phases), info.Name, info.ID)
			if len(info.AppHex) > 0 {
				Init(PhaseConfig{ID: info.ID, Name: info.Name, BinaryName: binaryName}, info.AppHex, info.NetHex)
			}
			CmdDescribe()
		}
	case "info":
		multiInfoV2(binaryName, phases)
	case "version":
		fmt.Printf("%s %s\n", binaryName, VersionString())
		for _, p := range phases {
			info := p.Info()
			fmt.Printf("  %-20s %s\n", info.ID, info.FullName)
		}
	case "transcribe":
		if err := CmdTranscribe(args); err != nil {
			fmt.Fprintf(os.Stderr, "transcribe: %v\n", err)
			os.Exit(1)
		}
	case "play-audio":
		if err := CmdPlayAudio(args); err != nil {
			fmt.Fprintf(os.Stderr, "play-audio: %v\n", err)
			os.Exit(1)
		}
	case "stop-audio":
		if err := CmdStopAudio(); err != nil {
			fmt.Fprintf(os.Stderr, "stop-audio: %v\n", err)
			os.Exit(1)
		}
	case "led-analyze":
		if err := CmdLEDAnalyze(args); err != nil {
			fmt.Fprintf(os.Stderr, "led-analyze: %v\n", err)
			os.Exit(1)
		}
	case "calibrate":
		if err := CmdCalibrate(args); err != nil {
			fmt.Fprintf(os.Stderr, "align: %v\n", err)
			os.Exit(1)
		}
	case "ports":
		if err := CmdPorts(); err != nil {
			fmt.Fprintf(os.Stderr, "ports: %v\n", err)
			os.Exit(1)
		}
	case "guide":
		CmdGuide()
	case "help", "-h", "--help":
		printMultiUsageV2(binaryName, phases)
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n\n", cmd)
		printMultiUsageV2(binaryName, phases)
		os.Exit(2)
	}
}

func parseRunFlags(args []string) *RunContext {
	fs := flag.NewFlagSet("run", flag.ExitOnError)

	// Legacy flags (still work, lower priority than instrument flags)
	uart := fs.String("uart", "", "UART device path (legacy — prefer --programmer)")
	jlink := fs.String("jlink", "", "J-Link serial number (legacy — prefer --programmer)")
	baud := fs.Int("baud", 230400, "UART baud rate")

	// Instrument flags: --<instrument> backend[:transport[:address]]
	programmer := fs.String("programmer", "", "Programmer — jlink, jlink:<serial>")
	ble := fs.String("ble", "", "BLE host — native, android:http, android:http:<port>")
	speaker := fs.String("speaker", "", "Speaker — native, android:adb, android:adb:<serial>")
	camera := fs.String("camera", "", "Camera — android:http, android:http:<port>")
	phone := fs.Bool("phone", false, "Shorthand: --ble android:http --speaker android:adb --camera android:http")

	// Station config (JSON persistence layer)
	stationCfg := fs.String("station-config", "", "Station config JSON file (persistent instrument config)")

	// Run options
	dutID := fs.String("dut-id", "DUT001", "Device under test ID")
	board := fs.String("board", "Omi CV1", "Board name")
	outputDir := fs.String("output", "runs", "Output directory")
	timeout := fs.Int("timeout", 120, "Test timeout in seconds")
	noEncrypt := fs.Bool("no-encrypt", false, "Skip encryption")
	noFlash := fs.Bool("no-flash", false, "Skip flash step")
	preserveUICR := fs.Bool("preserve-uicr", false, "Preserve UICR during flash")
	noUpload := fs.Bool("no-upload", false, "Skip upload step")
	continueOnFail := fs.Bool("continue-on-fail", false, "Continue pipeline even if a phase fails")
	serverURL := fs.String("server", "", "Override upload server URL")
	fwVersion := fs.String("fw-version", "", "Override firmware version string")
	verbose := fs.Bool("verbose", true, "Show measured values")
	fs.Parse(args)

	ctx := &RunContext{
		JLink:          *jlink,
		UARTPort:       *uart,
		Baud:           *baud,
		Timeout:        *timeout,
		DutID:          *dutID,
		Board:          *board,
		OutputDir:      *outputDir,
		NoFlash:        *noFlash,
		NoUpload:       *noUpload,
		NoEncrypt:      *noEncrypt,
		PreserveUICR:   *preserveUICR,
		ContinueOnFail: *continueOnFail,
		FWVersion:      *fwVersion,
		ServerURL:      *serverURL,
		Verbose:        *verbose,
		Meta:           map[string]string{},
	}

	// Priority: instrument flags > station-config JSON > legacy flags > auto-detect
	hasInstrumentFlags := *programmer != "" || *ble != "" || *speaker != "" || *camera != "" || *phone

	if hasInstrumentFlags {
		flags := InstrumentFlags{
			Programmer: ParseInstrumentSpec(*programmer),
			BLE:        ParseInstrumentSpec(*ble),
			Speaker:    ParseInstrumentSpec(*speaker),
			Camera:     ParseInstrumentSpec(*camera),
			Phone:      *phone,
		}

		// Bridge legacy --jlink flag
		if flags.Programmer.IsEmpty() && *jlink != "" {
			flags.Programmer = InstrumentSpec{Backend: "jlink", Address: *jlink}
		}

		flags.ApplyPhoneShorthand()

		detected := DetectAllInstruments()
		flags.AutoDetect(detected)

		set, err := flags.BuildInstrumentSet(*baud)
		if err != nil {
			fmt.Fprintf(os.Stderr, "instruments: %v\n", err)
			os.Exit(1)
		}
		ctx.Instruments = set

		// Load calibration + station identity from config even when instrument flags are used.
		// Try explicit --station-config first, then auto-detect station.json in CWD.
		cfgPath := *stationCfg
		if cfgPath == "" {
			if _, err := os.Stat("station.json"); err == nil {
				cfgPath = "station.json"
			}
		}
		if cfgPath != "" {
			if cfg, err := LoadStationConfig(cfgPath); err == nil {
				if cfg.Instruments.Camera.Vision != nil {
					ctx.VisionCalibration = cfg.Instruments.Camera.Vision
					if cam, ok := set.Camera.(*AndroidCamera); ok && cfg.Instruments.Camera.Vision.CameraCrop > 0 {
						cam.CropPercent = cfg.Instruments.Camera.Vision.CameraCrop
					}
				}
				if cfg.Station.ID != "" && StationID == "" {
					StationID = cfg.Station.ID
				}
				if cfg.Station.Location != "" && StationLocation == "" {
					StationLocation = cfg.Station.Location
				}
				if cfg.Station.Operator != "" && StationOperator == "" {
					StationOperator = cfg.Station.Operator
				}
			}
		}
	} else if *stationCfg != "" {
		cfg, err := LoadStationConfig(*stationCfg)
		if err != nil {
			fmt.Fprintf(os.Stderr, "station-config: %v\n", err)
			os.Exit(1)
		}
		reg := NewRegistry()
		set, err := reg.FromConfig(cfg)
		if err != nil {
			fmt.Fprintf(os.Stderr, "station-config: %v\n", err)
			os.Exit(1)
		}
		ctx.Instruments = set
		if cfg.Instruments.Camera.Vision != nil {
			ctx.VisionCalibration = cfg.Instruments.Camera.Vision
		}
		if cfg.Station.ID != "" && StationID == "" {
			StationID = cfg.Station.ID
		}
		if cfg.Station.Location != "" && StationLocation == "" {
			StationLocation = cfg.Station.Location
		}
		if cfg.Station.Operator != "" && StationOperator == "" {
			StationOperator = cfg.Station.Operator
		}
	} else {
		reg := NewRegistry()
		ctx.Instruments = reg.FromRunContext(ctx)
	}

	return ctx
}

func writeAndUploadResult(ctx *RunContext, info PhaseInfo, result *PhaseResult) {
	summary := result.Summary()

	deviceID := ctx.DutID
	serialNumber := ""
	if id, ok := result.Meta["device_id"]; ok && id != "" {
		deviceID = id
	}
	if sn, ok := result.Meta["provision_serial"]; ok && sn != "" {
		serialNumber = sn
	}

	fctData := FCTResults{
		Timestamp: time.Now().UTC().Format(time.RFC3339),
		Station: &StationMetadata{
			ID:          StationID,
			Location:    StationLocation,
			Operator:    StationOperator,
			Software:    StationVersionString(),
			Instruments: ctx.Instruments.Describe(),
		},
		Results:    result.Results,
		Summary:    summary,
		GroupOrder: result.GroupOrder,
	}
	fctJSON, _ := json.MarshalIndent(fctData, "", "  ")
	resultsFile := fmt.Sprintf("%s_results.json", info.ID)
	os.WriteFile(filepath.Join(ctx.RunDir, resultsFile), fctJSON, 0644)

	var elapsed float64
	for _, r := range result.Results {
		elapsed += float64(r.DurationMs) / 1000.0
	}

	manifest := RunManifest{
		RunID:          ctx.RunID,
		Timestamp:      time.Now().UTC().Format(time.RFC3339),
		ProgramID:      ANFProgramID,
		Stage:          info.Stage,
		Purpose:        info.Purpose,
		DeviceID:       deviceID,
		SerialNumber:   serialNumber,
		Board:          ctx.Board,
		Firmware:       FirstNonEmpty(result.Meta["fw"], ProgramVersionString()),
		FWHash:         AppHash,
		Host:           StationID,
		Operator:       StationOperator,
		Location:       StationLocation,
		Instruments:    ctx.Instruments.Describe(),
		PartNumber:     "OMI-CV1-NRF5340",
		ProductName:    "Omi CV1 Wearable",
		ReleaseVersion: ReleaseVersionString(),
		ProgramVer:     ProgramVersionString(),
		StationVer:     StationVersionString(),
		Overall:        summary.Verdict,
		Passed:         summary.Pass,
		Failed:         summary.Fail,
		Skipped:        summary.Skip,
		Total:          summary.Total,
		ElapsedS:       elapsed,
		ResultsFile:    resultsFile,
		Gates:          map[string]Gate{info.Stage: {Verdict: summary.Verdict}},
		FirmwareHashes: buildFirmwareHashes(),
		Meta:           result.Meta,
	}
	manifestJSON, _ := json.MarshalIndent(manifest, "", "  ")
	os.WriteFile(filepath.Join(ctx.RunDir, "manifest.json"), manifestJSON, 0644)

	fmt.Printf("\n%s\n", strings.Repeat("=", 50))
	fmt.Printf("%s: %dP / %dF / %dS  Overall: %s\n", info.Name, summary.Pass, summary.Fail, summary.Skip, summary.Verdict)
	fmt.Printf("%s\n", strings.Repeat("=", 50))

	for _, r := range result.Results {
		icon := map[string]string{"PASS": "P", "FAIL": "F", "SKIP": "S"}[r.Verdict]
		if icon == "" {
			icon = "?"
		}
		if ctx.Verbose {
			detail := formatResultDetail(r)
			if detail != "" {
				fmt.Printf("  [%s] %-25s — %s\n", icon, r.TestID, detail)
			} else {
				fmt.Printf("  [%s] %s\n", icon, r.TestID)
			}
		} else {
			fmt.Printf("  [%s] %s\n", icon, r.TestID)
		}
	}

	if ctx.Pipeline {
		fmt.Printf("\nRun dir: %s\n", ctx.RunDir)
		return
	}

	uploadPath := ctx.RunDir
	if ctx.NoEncrypt {
		fmt.Printf("\nRun dir: %s\n", ctx.RunDir)
	} else if ANFPublicKey != "" {
		fmt.Println()
		agePath, err := EncryptRunDir(ctx.RunDir)
		if err != nil {
			fmt.Fprintf(os.Stderr, "encrypt: %v\n", err)
			return
		}
		fmt.Printf("Encrypted: %s\n", agePath)
		os.RemoveAll(ctx.RunDir)
		uploadPath = agePath
	} else {
		fmt.Printf("\nRun dir: %s\n", ctx.RunDir)
		fmt.Println("WARNING: no age key — results saved in plaintext (dev mode)")
	}

	if !ctx.NoUpload && !ctx.NoEncrypt && IsPlatformMode() {
		fmt.Println("\nUploading to server...")
		uploadArgs := []string{"--file", uploadPath}
		if ctx.ServerURL != "" {
			uploadArgs = append(uploadArgs, "--server", ctx.ServerURL)
		}
		if err := CmdUpload(uploadArgs); err != nil {
			fmt.Fprintf(os.Stderr, "  upload failed: %v\n", err)
			fmt.Println("  (encrypted file preserved for manual upload)")
		}
	}
}

func formatResultDetail(r TestResult) string {
	detail := ""
	if r.Measured != nil && r.Measured != "" {
		detail = fmt.Sprintf("%v", r.Measured)
		if r.Units != "" {
			detail += " " + r.Units
		}
		limits := ""
		if r.LowerLimit != nil && r.LowerLimit != "" {
			limits += fmt.Sprintf("min:%v", r.LowerLimit)
		}
		if r.UpperLimit != nil && r.UpperLimit != "" {
			if limits != "" {
				limits += " "
			}
			limits += fmt.Sprintf("max:%v", r.UpperLimit)
		}
		if limits != "" {
			detail += " (" + limits + ")"
		}
	}
	if r.Detail != "" && detail == "" {
		detail = r.Detail
	}
	return detail
}

func runPipelineV2(binaryName string, phases []Phase, args []string) {
	start := time.Now()

	phaseNames := make([]string, len(phases))
	for i, p := range phases {
		phaseNames[i] = p.Info().Name
	}
	fmt.Println(strings.Repeat("=", 60))
	fmt.Printf("  %s — Manufacturing Pipeline  [Station: %s]\n", binaryName, StationID)
	fmt.Printf("  Phases: %s\n", strings.Join(phaseNames, " → "))
	fmt.Println(strings.Repeat("=", 60))
	fmt.Println()

	if err := ValidateStation(); err != nil {
		fmt.Fprintf(os.Stderr, "pipeline: %v\n", err)
		os.Exit(1)
	}

	ctx := parseRunFlags(args)
	ctx.Pipeline = true

	if err := ctx.Instruments.OpenAll(bgCtx()); err != nil {
		fmt.Fprintf(os.Stderr, "instruments: %v\n", err)
		os.Exit(1)
	}
	defer ctx.Instruments.CloseAll()

	var runs []phaseRunResult
	allPass := true
	failedAt := -1

	var prevInfo PhaseInfo
	for i, p := range phases {
		info := p.Info()

		if i > 0 {
			cleanupJLinkProcesses()
			ctx.Instruments.PhaseTeardown(bgCtx())
		}

		// Auto re-provision: previous phase enabled APPROTECT, so next phase
		// needs --recover (which wipes UICR). Restore UICR before continuing.
		if i > 0 && prevInfo.CausesAPROTECT && ctx.PipelineSerial != "" {
			fmt.Printf("[%d/%d] Re-Provision (auto — %s enables APPROTECT)\n", i+1, len(phases), prevInfo.Name)
			fmt.Println(strings.Repeat("-", 40))
			rpResults, rpErr := ReProvision(ctx.JLink, ctx.PipelineSerial)
			rpRun := phaseRunResult{
				Info: PhaseInfo{ID: "reprovision", Name: "Re-Provision", Stage: "reprovision"},
				Result: &PhaseResult{Results: rpResults, Meta: map[string]string{}},
				Error:  rpErr,
			}
			runs = append(runs, rpRun)
			if rpErr != nil {
				allPass = false
				failedAt = i
				fmt.Printf("  Re-Provision FAILED: %v — stopping pipeline.\n\n", rpErr)
				break
			}
			cleanupJLinkProcesses()
		}

		if len(info.AppHex) > 0 {
			Init(PhaseConfig{
				ID: info.ID, Name: info.Name, FullName: info.FullName,
				Stage: info.Stage, BinaryName: binaryName,
			}, info.AppHex, info.NetHex)
		}

		if err := ctx.Instruments.CheckCapabilities(info.Capabilities); err != nil {
			fmt.Fprintf(os.Stderr, "  %s: %v — stopping pipeline.\n\n", info.Name, err)
			allPass = false
			failedAt = i
			runs = append(runs, phaseRunResult{Info: info, Error: err})
			break
		}

		phaseStart := time.Now()
		fmt.Printf("[%d/%d] %s\n", i+1, len(phases), info.Name)
		fmt.Println(strings.Repeat("-", 40))

		pctx := &RunContext{
			JLink: ctx.JLink, UARTPort: ctx.UARTPort,
			Baud: ctx.Baud, Timeout: ctx.Timeout,
			DutID: ctx.DutID, Board: ctx.Board, OutputDir: ctx.OutputDir,
			NoFlash: ctx.NoFlash, NoUpload: true, NoEncrypt: true,
			PreserveUICR:    ctx.PreserveUICR,
			PipelineChipUID: ctx.PipelineChipUID,
			PipelineSerial:  ctx.PipelineSerial,
			FWVersion:    ctx.FWVersion, ServerURL: ctx.ServerURL,
			Pipeline: true, Verbose: ctx.Verbose,
			Meta:        map[string]string{},
			Instruments: ctx.Instruments,
		}

		result, err := p.Run(pctx)
		dur := time.Since(phaseStart)

		// After Provision succeeds, propagate identity to subsequent phases.
		if info.ID == "provision" && err == nil && result != nil && result.Verdict() == "PASS" {
			if uid, ok := result.Meta["chip_uid"]; ok && uid != "" {
				ctx.PipelineChipUID = uid
			}
			if sn, ok := result.Meta["provision_serial"]; ok && sn != "" {
				ctx.PipelineSerial = sn
			}
		}

		// UICR end-of-phase gate: verify serial is present after every non-provision phase.
		// Skip when phase enables APPROTECT — J-Link can't read UICR, and Re-Provision handles it next.
		if info.ID != "provision" && !info.CausesAPROTECT && err == nil && result != nil && result.Verdict() == "PASS" && ctx.JLink != "" {
			gate := VerifyUICRGate(ctx.JLink, ctx.PipelineSerial)
			result.Results = append(result.Results, gate)
			if gate.Verdict == "FAIL" {
				err = fmt.Errorf("UICR gate: %s", gate.Detail)
			}
		}

		run := phaseRunResult{Info: info, Result: result, Duration: dur, Error: err}
		runs = append(runs, run)

		if err != nil || (result != nil && result.Verdict() == "FAIL") {
			allPass = false
			if failedAt < 0 {
				failedAt = i
			}
			if err != nil {
				fmt.Printf("  %s ERROR: %v\n", info.Name, err)
			}
			if ctx.ContinueOnFail {
				fmt.Printf("  %s FAILED — continuing (--continue-on-fail).\n\n", info.Name)
			} else {
				fmt.Printf("  %s FAILED — stopping pipeline.\n\n", info.Name)
				break
			}
		}
		fmt.Println()
		prevInfo = info
	}

	// Add SKIP entries for remaining phases (only those not already run)
	if failedAt >= 0 && !ctx.ContinueOnFail {
		failedName := phases[failedAt].Info().Name
		for j := failedAt + 1; j < len(phases); j++ {
			runs = append(runs, phaseRunResult{
				Info:  phases[j].Info(),
				Error: fmt.Errorf("Skipped — %s failed", failedName),
			})
		}
	}

	elapsed := time.Since(start)

	fmt.Println(strings.Repeat("=", 60))
	fmt.Println("  Manufacturing Pipeline Summary")
	fmt.Println(strings.Repeat("=", 60))

	for _, r := range runs {
		verdict := "SKIP"
		if r.Result != nil {
			verdict = r.Result.Verdict()
		}
		icon := map[string]string{"PASS": "P", "FAIL": "F", "SKIP": "S"}[verdict]
		fmt.Printf("  [%s] %-20s %s  (%.1fs)\n", icon, r.Info.Name, verdict, r.Duration.Seconds())
	}
	fmt.Println(strings.Repeat("-", 60))
	verdict := "PASS"
	if !allPass {
		verdict = "FAIL"
	}
	fmt.Printf("  Overall: %s  (%s)\n", verdict, formatPipelineDuration(elapsed))
	fmt.Println(strings.Repeat("=", 60))

	savePipelineReportFromRuns(runs, ctx, verdict, elapsed)

	if !allPass {
		os.Exit(1)
	}
}

type phaseRunResult struct {
	Info     PhaseInfo
	Result   *PhaseResult
	Duration time.Duration
	Error    error
}

func savePipelineReportFromRuns(runs []phaseRunResult, ctx *RunContext, verdict string, elapsed time.Duration) {
	now := time.Now().UTC()
	tsStr := now.Format("20060102-150405")

	deviceID := ctx.DutID
	serialNumber := ""

	// Collect device identity from phase results.
	// Provision's chip_uid is authoritative — it matches the platform's persistent_id.
	// UART autotest's device_id (FICR DEVICEID) differs from chip_uid on nRF5340.
	for _, r := range runs {
		if r.Result == nil {
			continue
		}
		if uid, ok := r.Result.Meta["chip_uid"]; ok && uid != "" {
			deviceID = uid
		} else if id, ok := r.Result.Meta["device_id"]; ok && id != "" && deviceID == ctx.DutID {
			deviceID = id
		}
		if sn, ok := r.Result.Meta["provision_serial"]; ok && sn != "" {
			serialNumber = sn
		}
	}

	runName := fmt.Sprintf("MFG-%s_%s", strings.ToUpper(strings.ReplaceAll(deviceID, " ", "-")), tsStr)
	runDir := fmt.Sprintf("runs/%s", runName)
	phasesDir := filepath.Join(runDir, "phases")
	os.MkdirAll(phasesDir, 0755)

	var allTests []TestResult
	var phaseOrder []PhaseOrderEntry
	var groupOrder []string
	gates := map[string]Gate{}
	totalP, totalF, totalS := 0, 0, 0
	allFWHashes := map[string]string{}

	// Setup phase
	stationTest := SetupResult("station_validate", "PASS",
		fmt.Sprintf("Station %s (%s) — %s", StationID, StationLocation, StationOperator), 0)
	stationTest.Phase = "Setup"
	stationTest.Group = "Setup > Setup"
	allTests = append(allTests, stationTest)
	totalP++
	phaseOrder = append(phaseOrder, PhaseOrderEntry{Name: "Setup", Groups: []string{"Setup"}})
	groupOrder = append(groupOrder, "Setup > Setup")

	// Phase results
	for _, r := range runs {
		phaseVerdict := "SKIP"
		if r.Result != nil {
			phaseVerdict = r.Result.Verdict()
		}
		gates[r.Info.Stage] = Gate{Verdict: phaseVerdict}

		if r.Result == nil {
			allTests = append(allTests, TestResult{
				TestID: r.Info.ID + "_skipped", Verdict: "SKIP",
				Phase: r.Info.Name, Group: r.Info.Name + " > Tests", Detail: r.Error.Error(),
			})
			totalS++
			phaseOrder = append(phaseOrder, PhaseOrderEntry{Name: r.Info.Name, Groups: []string{"Tests"}})
			groupOrder = append(groupOrder, r.Info.Name+" > Tests")
			continue
		}

		seen := map[string]bool{}
		var groups []string
		for _, g := range r.Result.GroupOrder {
			if !seen[g] {
				groups = append(groups, g)
				seen[g] = true
			}
		}

		for _, t := range r.Result.Results {
			t.Phase = r.Info.Name
			if t.Group == "" {
				t.Group = "Tests"
			}
			if !seen[t.Group] {
				groups = append(groups, t.Group)
				seen[t.Group] = true
			}
			switch t.Verdict {
			case "PASS":
				totalP++
			case "FAIL":
				totalF++
			case "SKIP":
				totalS++
			}
			t.Group = r.Info.Name + " > " + t.Group
			allTests = append(allTests, t)
		}
		phaseOrder = append(phaseOrder, PhaseOrderEntry{Name: r.Info.Name, Groups: groups})
		for _, g := range groups {
			groupOrder = append(groupOrder, r.Info.Name+" > "+g)
		}

		// Move phase run dir into pipeline dir
		if r.Result != nil && ctx != nil {
			// Collect firmware hashes from phase
			if AppHash != "" {
				allFWHashes[r.Info.Name+" APP"] = AppHash
			}
			if NetHash != "" {
				allFWHashes[r.Info.Name+" NET"] = NetHash
			}
		}
	}

	// Teardown phase
	mergeTest := TeardownResult("results_merge", "PASS",
		fmt.Sprintf("%d tests from %d phases merged", totalP+totalF+totalS, len(runs)), 0)
	mergeTest.Phase = "Teardown"
	mergeTest.Group = "Teardown > Teardown"
	allTests = append(allTests, mergeTest)
	totalP++
	phaseOrder = append(phaseOrder, PhaseOrderEntry{Name: "Teardown", Groups: []string{"Teardown"}})
	groupOrder = append(groupOrder, "Teardown > Teardown")

	mergedResults := FCTResults{
		Timestamp: now.Format(time.RFC3339),
		Station: &StationMetadata{
			ID:          StationID,
			Location:    StationLocation,
			Operator:    StationOperator,
			Software:    StationVersionString(),
			Instruments: ctx.Instruments.Describe(),
		},
		Results:    allTests,
		Summary: FCTSummary{
			Pass: totalP, Fail: totalF, Skip: totalS,
			Total: totalP + totalF + totalS, Verdict: verdict,
		},
		GroupOrder: groupOrder,
		PhaseOrder: phaseOrder,
	}
	mergedJSON, _ := json.MarshalIndent(mergedResults, "", "  ")
	os.WriteFile(filepath.Join(runDir, "manufacturing_results.json"), mergedJSON, 0644)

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
		Purpose:        "Manufacturing Pipeline",
		DeviceID:       deviceID,
		SerialNumber:   serialNumber,
		Board:          ctx.Board,
		Firmware:       fwVersion,
		Host:           StationID,
		Operator:       StationOperator,
		Location:       StationLocation,
		Instruments:    ctx.Instruments.Describe(),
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
	}
	manifestJSON, _ := json.MarshalIndent(manifest, "", "  ")
	os.WriteFile(filepath.Join(runDir, "manifest.json"), manifestJSON, 0644)

	fmt.Printf("\n  Merged report: %s (%d tests from %d phases)\n", runDir, len(allTests), len(runs))

	if err := GeneratePipelineReport(runDir); err != nil {
		fmt.Fprintf(os.Stderr, "  WARNING: pipeline report: %v\n", err)
	}

	GenerateANFReport(runDir)

	if IsPlatformMode() {
		agePath, err := EncryptRunDir(runDir)
		if err != nil {
			fmt.Fprintf(os.Stderr, "  WARNING: encrypt failed: %v\n", err)
			return
		}
		os.RemoveAll(runDir)
		if err := UploadFile(agePath, EffectiveBaseURL()+"/api/v1/upload", ANFToken); err != nil {
			fmt.Fprintf(os.Stderr, "  WARNING: upload failed: %v\n", err)
		}
	}
}

func multiInfoV2(binaryName string, phases []Phase) {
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
		info := p.Info()
		appKB := len(info.AppHex) / 1024
		netKB := len(info.NetHex) / 1024
		fwInfo := ""
		if appKB > 0 {
			fwInfo = fmt.Sprintf(" (APP %dKB, NET %dKB)", appKB, netKB)
		}
		fmt.Printf("  %d. %-15s %s%s\n", i+1, info.ID, info.FullName, fwInfo)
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
		fmt.Printf("  Platform:   %s\n", EffectiveBaseURL())
	}
}

func printSingleUsage(info PhaseInfo) {
	sid := StationID
	if sid == "" {
		sid = "(NOT SET)"
	}
	bin := info.BinaryName
	fmt.Printf(`%s — Omi CV1 %s
Station: %s

Usage:
  %s <command> [options]

Commands:
  flash       Flash firmware to device via nrfjprog + J-Link
  run         Full pipeline: flash → test → encrypt → upload
  upload      Upload encrypted .age run to server
  describe    Show embedded firmware details
  doctor      Check prerequisites + scan instruments
  guide       Station operator guide (setup, examples, troubleshooting)
  ports       List available serial ports
  info        Show station identity
  version     Print version
  help        Print this help

Instruments (run):
  --programmer <spec>   jlink, jlink:<serial>
  --ble <spec>          native, android:http, android:http:<port>
  --speaker <spec>      native, android:adb, android:adb:<serial>
  --camera <spec>       android:http, android:http:<port>
  --power <spec>        ppk2, ppk2:<serial>, none
  --phone               Shorthand for --ble android:http --speaker android:adb --camera android:http

Run options:
  --baud <rate>         UART baud rate (default: 230400)
  --dut-id <id>         Device identifier (default: DUT001)
  --output <dir>        Output directory (default: ./runs)
  --no-flash            Skip flash step
  --no-upload           Skip upload step
  --no-encrypt          Skip encryption
  --preserve-uicr       Preserve UICR during flash
  --station-config <f>  Station config JSON (persistent instrument config)

`, bin, info.FullName, sid, bin)

	fmt.Printf(`Examples:
  %s run                                 # auto-detect all instruments
  %s run --phone                         # use Android phone for BLE + speaker + camera
  %s run --programmer jlink:69730329     # specific J-Link probe
  %s run --ble native --speaker native   # Mac-only (host BLE + speakers)
  %s run --phone --ble native            # phone speaker + camera, host BLE
  %s run --no-flash                      # skip flash, test only
  %s doctor                              # scan all instruments
`, bin, bin, bin, bin, bin, bin, bin)
}

func printMultiUsageV2(binaryName string, phases []Phase) {
	phaseNames := make([]string, len(phases))
	for i, p := range phases {
		phaseNames[i] = p.Info().Name
	}
	pipelineStr := strings.Join(phaseNames, " → ")

	sid := StationID
	if sid == "" {
		sid = "(NOT SET)"
	}

	fmt.Printf(`%s — Omi CV1 Manufacturing Station
Station: %s | Version: %s

Usage:
  %s <phase> <command> [options]    Run a single phase
  %s run [options]                  Run all phases: %s
  %s doctor                         Check all prerequisites
  %s describe                       Show all embedded firmware
  %s info                           Station identity + security config
  %s version                        Print version

Phases:
`, binaryName, sid, VersionString(),
		binaryName, binaryName, pipelineStr,
		binaryName, binaryName, binaryName, binaryName)

	for _, p := range phases {
		info := p.Info()
		fmt.Printf("  %-15s %s\n", info.ID, info.FullName)
	}

	fmt.Printf(`
Instruments:
  --programmer <spec>   jlink, jlink:<serial>
  --ble <spec>          native, android:http, android:http:<port>
  --speaker <spec>      native, android:adb, android:adb:<serial>
  --camera <spec>       android:http, android:http:<port>
  --phone               Shorthand for --ble android:http --speaker android:adb --camera android:http

Examples:
  %[1]s run                                # Full manufacturing run
  %[1]s run --phone                        # Full run with Android phone instruments
  %[1]s provision run                      # Just provision a device
  %[1]s fct run --programmer jlink:69730329  # FCT with specific J-Link
  %[1]s system run --phone --ble native    # System test: phone speaker + camera, host BLE
  %[1]s doctor                             # Scan all prerequisites + instruments
`, binaryName)
}

func cleanupJLinkProcesses() {
	exec.Command("pkill", "-9", "-f", "nrfjprog").Run()
	exec.Command("pkill", "-9", "-f", "jlinkarm").Run()
	exec.Command("pkill", "-9", "-f", "JLinkGUIServer").Run()
	time.Sleep(3 * time.Second)
	exec.Command("nrfjprog", "--memrd", "0x00FF8200", "--n", "4").Run()
	exec.Command("pkill", "-9", "-f", "jlinkarm").Run()
	time.Sleep(2 * time.Second)
}

func formatPipelineDuration(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%.1fs", d.Seconds())
	}
	m := int(d.Minutes())
	s := d.Seconds() - float64(m*60)
	return fmt.Sprintf("%dm%.0fs", m, s)
}
