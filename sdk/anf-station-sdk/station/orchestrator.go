package station

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	anf "anandfactory/sdk"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"
)

type CommandFunc func(args []string) error
type DoctorFunc func()
type TuneFunc func(phase Phase, args []string)

var (
	commandHooks = map[string]CommandFunc{}
	doctorHook   DoctorFunc
	tuneHook     TuneFunc
)

func RegisterCommand(name string, fn CommandFunc)   { commandHooks[name] = fn }
func RegisterDoctorHook(fn DoctorFunc)              { doctorHook = fn }
func RegisterTuneHook(fn TuneFunc)                  { tuneHook = fn }

func bgCtx() context.Context { return context.Background() }

func RunSingle(phase Phase) {
	info := phase.Info()
	InitViper()
	ValidatePlatformVars()

	Init(PhaseConfig{
		ID: info.ID, Name: info.Name, FullName: info.FullName,
		Stage: info.Stage, Purpose: info.Purpose, BinaryName: info.BinaryName,
	}, info.AppHex(), info.NetHex())
	RegisterPhaseForDescribe(phase)

	if len(info.GoldenJSON()) > 0 {
		if err := VerifyGoldenManifest(info.GoldenJSON(), info.AppHex(), info.NetHex()); err != nil {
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

	if hook, ok := commandHooks[cmd]; ok {
		if err := hook(args); err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", cmd, err)
			os.Exit(1)
		}
		return
	}

	switch cmd {
	case "tune":
		if tuneHook != nil {
			tuneHook(phase, args)
		} else {
			fmt.Fprintf(os.Stderr, "tune: not registered — import the phase's tune package\n")
			os.Exit(1)
		}
	case "run":
		StartLogCapture()
		ctx := ParseRunFlags(args)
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
		result, err := phase.Run(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "run: %v\n", err)
		}
		if result != nil {
			WriteAndUploadResult(ctx, info, result)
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
	case "ports":
		if err := CmdPorts(); err != nil {
			fmt.Fprintf(os.Stderr, "ports: %v\n", err)
			os.Exit(1)
		}
	case "config":
		CmdConfig()
	case "describe":
		CmdDescribe()
	case "doctor":
		if doctorHook != nil {
			doctorHook()
		}
		phase.Doctor()
	case "info":
		PrintInfo()
	case "version":
		fmt.Printf("Program:  %s\n", ProgramVersionString())
		fmt.Printf("Station:  %s\n", StationVersionString())
	case "help", "-h", "--help":
		printSingleUsage(info)
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n\n", cmd)
		printSingleUsage(info)
		os.Exit(2)
	}
}

func RunMultiV2(binaryName string, phases []Phase) {
	InitViper()
	ValidatePlatformVars()

	if len(phases) > 0 {
		first := phases[0].Info()
		Init(PhaseConfig{
			ID: first.ID, Name: first.Name, FullName: first.FullName,
			Stage: first.Stage, BinaryName: binaryName,
		}, first.AppHex(), first.NetHex())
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
			fmt.Fprintf(os.Stderr, "Commands: flash, run, upload, config, describe, doctor, info, version\n")
			os.Exit(2)
		}
		info := p.Info()
		if len(info.AppHex()) > 0 {
			Init(PhaseConfig{
				ID: info.ID, Name: info.Name, FullName: info.FullName,
				Stage: info.Stage, BinaryName: binaryName,
			}, info.AppHex(), info.NetHex())
		}

		subcmd := args[0]
		if hook, ok := commandHooks[subcmd]; ok {
			if err := hook(args[1:]); err != nil {
				fmt.Fprintf(os.Stderr, "%s: %v\n", subcmd, err)
				os.Exit(1)
			}
			return
		}

		switch subcmd {
		case "run":
			StartLogCapture()
			ctx := ParseRunFlags(args[1:])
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
				WriteAndUploadResult(ctx, info, result)
			}
			if err != nil {
				os.Exit(1)
			}
		case "tune":
			if tuneHook != nil {
				tuneHook(p, args[1:])
			} else {
				fmt.Fprintf(os.Stderr, "tune: not registered\n")
				os.Exit(1)
			}
		case "upload":
			if err := CmdUpload(args[1:]); err != nil {
				fmt.Fprintf(os.Stderr, "upload: %v\n", err)
				os.Exit(1)
			}
		case "config":
			CmdConfig()
		case "describe":
			CmdDescribe()
		case "doctor":
			if doctorHook != nil {
				doctorHook()
			}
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

	if hook, ok := commandHooks[cmd]; ok {
		if err := hook(args); err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", cmd, err)
			os.Exit(1)
		}
		return
	}

	switch cmd {
	case "run":
		runPipelineV2(binaryName, phases, args)
	case "config":
		CmdConfig()
	case "doctor":
		if doctorHook != nil {
			doctorHook()
		}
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
			if len(info.AppHex()) > 0 {
				Init(PhaseConfig{ID: info.ID, Name: info.Name, BinaryName: binaryName}, info.AppHex(), info.NetHex())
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
	case "ports":
		if err := CmdPorts(); err != nil {
			fmt.Fprintf(os.Stderr, "ports: %v\n", err)
			os.Exit(1)
		}
	case "help", "-h", "--help":
		printMultiUsageV2(binaryName, phases)
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n\n", cmd)
		printMultiUsageV2(binaryName, phases)
		os.Exit(2)
	}
}

func ParseRunFlags(args []string) *RunContext {
	fs := pflag.NewFlagSet("run", pflag.ExitOnError)

	fs.String("programmer", "", "Programmer — jlink, jlink:<serial>")
	fs.String("ble", "", "BLE host — native, android:http, android:http:<port>")
	fs.String("speaker", "", "Speaker — native, android:adb, android:adb:<serial>")
	fs.String("camera", "", "Camera — android:http, android:http:<port>")
	fs.String("power", "", "Power profiler — ppk2, ppk2:<serial>, none")

	fs.String("dut-id", "", "Device under test ID")
	fs.String("board", "", "Board name")
	fs.String("output", "", "Output directory")
	fs.Int("timeout", 0, "Test timeout in seconds")
	fs.Int("baud", 0, "UART baud rate")
	fs.Bool("no-encrypt", false, "Skip encryption")
	fs.Bool("no-flash", false, "Skip flash step")
	fs.Bool("preserve-uicr", false, "Preserve UICR during flash")
	fs.Bool("no-upload", false, "Skip upload step")
	fs.Bool("continue-on-fail", false, "Continue pipeline even if a phase fails")
	fs.String("server", "", "Override upload server URL")
	fs.String("fw-version", "", "Override firmware version string")
	fs.Bool("verbose", false, "Show measured values")
	fs.String("only", "", "Run only tests with these tags (comma-separated)")
	fs.String("skip", "", "Skip tests with these tags (comma-separated)")

	fs.Parse(args)

	viper.BindPFlag("instruments.programmer", fs.Lookup("programmer"))
	viper.BindPFlag("instruments.ble", fs.Lookup("ble"))
	viper.BindPFlag("instruments.speaker", fs.Lookup("speaker"))
	viper.BindPFlag("instruments.camera", fs.Lookup("camera"))
	viper.BindPFlag("instruments.power", fs.Lookup("power"))
	viper.BindPFlag("instruments.uart.baud", fs.Lookup("baud"))
	viper.BindPFlag("run.dut_id", fs.Lookup("dut-id"))
	viper.BindPFlag("run.board", fs.Lookup("board"))
	viper.BindPFlag("run.output", fs.Lookup("output"))
	viper.BindPFlag("run.timeout", fs.Lookup("timeout"))
	viper.BindPFlag("run.no_encrypt", fs.Lookup("no-encrypt"))
	viper.BindPFlag("run.no_flash", fs.Lookup("no-flash"))
	viper.BindPFlag("run.preserve_uicr", fs.Lookup("preserve-uicr"))
	viper.BindPFlag("run.no_upload", fs.Lookup("no-upload"))
	viper.BindPFlag("run.continue_on_fail", fs.Lookup("continue-on-fail"))
	viper.BindPFlag("run.server", fs.Lookup("server"))
	viper.BindPFlag("run.fw_version", fs.Lookup("fw-version"))
	viper.BindPFlag("run.verbose", fs.Lookup("verbose"))

	return ConfigToRunContext(fs)
}

func WriteAndUploadResult(ctx *RunContext, info PhaseInfo, result *PhaseResult) {
	p := GetProduct()
	summary := result.Summary()

	deviceID := ctx.DutID
	serialNumber := ""
	if ctx.Identity != nil {
		if ctx.Identity.ChipUID != "" {
			deviceID = ctx.Identity.ChipUID
		}
		if ctx.Identity.Serial != "" {
			serialNumber = ctx.Identity.Serial
		}
	}
	if deviceID == ctx.DutID {
		if id, ok := result.Meta["device_id"]; ok && id != "" {
			deviceID = id
		}
	}
	if sn, ok := result.Meta["provision_serial"]; ok && sn != "" {
		serialNumber = sn
	}

	hwIDs := ctx.ReadHWIDs()
	if hwIDs.BoardRev == "" && ctx.PipelineBoardRev != "" {
		hwIDs.BoardRev = ctx.PipelineBoardRev
	}
	if hwIDs.BoardRev == "" && BoardRev != "" {
		hwIDs.BoardRev = BoardRev
	}

	machineInfo := GetMachineInfo()

	fctData := FCTResults{
		Timestamp: time.Now().UTC().Format(time.RFC3339),
		Station: &StationMetadata{
			ID:          StationID,
			Location:    StationLocation,
			Operator:    StationOperator,
			Software:    StationVersionString(),
			Machine:     machineInfo,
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
		BoardRevision:  hwIDs.BoardRev,
		HWIDs:          hwIDs,
		Board:          ctx.Board,
		Firmware:       ProgramVersionString(),
		FWHash:         AppHash,
		Host:           StationID,
		Operator:       StationOperator,
		Location:       StationLocation,
		Machine:        machineInfo,
		Instruments:    ctx.Instruments.Describe(),
		PartNumber:     p.PartNumber,
		ProductName:    p.Name,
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
		FirmwareHashes: BuildFirmwareHashes(),
		Subunits:       BuildSubunits(hwIDs),
		Meta:           MergeMeta(result.Meta, BuildMachineMeta(machineInfo, ctx.Instruments.Describe())),
	}
	manifestJSON, _ := json.MarshalIndent(manifest, "", "  ")
	os.WriteFile(filepath.Join(ctx.RunDir, "manifest.json"), manifestJSON, 0644)

	PrintVerdictBanner(info.Name, summary.Verdict, summary.Pass, summary.Fail, summary.Skip,
		fmt.Sprintf("%.1fs", elapsed))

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

	logData := StopLogCapture()

	logPath := ""
	if len(logData) > 0 && ctx.RunDir != "" {
		phase := ActivePhase()
		logName := "run_log.txt"
		if phase.Stage != "" {
			logName = phase.Stage + "_log.txt"
		}
		logPath = filepath.Join(ctx.RunDir, logName)
		os.WriteFile(logPath, logData, 0644)
	}

	if !ctx.NoUpload && IsPlatformMode() && Platform() != nil && ANFStationUUID != "" {
		fmt.Println("\nUploading to platform via SDK...")
		manifestPath := filepath.Join(ctx.RunDir, "manifest.json")
		opts := &anf.UploadRunOptions{
			ResultsPath: filepath.Join(ctx.RunDir, fmt.Sprintf("%s_results.json", info.ID)),
			LogPath:     logPath,
		}
		reportPath := filepath.Join(ctx.RunDir, info.ID+"_report.html")
		if _, err := os.Stat(reportPath); err == nil {
			opts.ReportPath = reportPath
		}
		run, err := Platform().UploadRun(context.Background(), ANFStationUUID, manifestPath, opts)
		if err != nil {
			fmt.Fprintf(os.Stderr, "  upload failed: %v\n", err)
			fmt.Println("  (run dir preserved for manual upload)")
		} else {
			fmt.Printf("  Uploaded: run %s — %s\n", run.RunID, run.Verdict)
			if run.HasLog {
				fmt.Println("  Log attached")
			}
		}
	} else if !ctx.NoUpload && IsPlatformMode() {
		fmt.Println("\nUploading to server (legacy)...")
		if !ctx.NoEncrypt && ANFPublicKey != "" {
			agePath, err := EncryptRunDir(ctx.RunDir)
			if err != nil {
				fmt.Fprintf(os.Stderr, "encrypt: %v\n", err)
				return
			}
			os.RemoveAll(ctx.RunDir)
			uploadArgs := []string{"--file", agePath}
			if ctx.ServerURL != "" {
				uploadArgs = append(uploadArgs, "--server", ctx.ServerURL)
			}
			if err := CmdUpload(uploadArgs); err != nil {
				fmt.Fprintf(os.Stderr, "  upload failed: %v\n", err)
			}
			return
		}
	}

	reportPath := filepath.Join(ctx.RunDir, info.ID+"_report.html")
	if _, err := os.Stat(reportPath); err != nil {
		reportPath = ""
	}
	PrintNextSteps(summary.Verdict, ctx.RunDir, reportPath, manifest.SerialNumber)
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
	StartLogCapture()
	start := time.Now()

	phaseNames := make([]string, len(phases))
	for i, p := range phases {
		phaseNames[i] = p.Info().Name
	}
	fmt.Println(strings.Repeat("=", 60))
	fmt.Printf("  %s — %s Manufacturing Pipeline  [Station: %s]\n", binaryName, productShortName(), StationID)
	fmt.Printf("  Phases: %s\n", strings.Join(phaseNames, " → "))
	fmt.Println(strings.Repeat("=", 60))
	fmt.Println()

	if err := ValidateStation(); err != nil {
		fmt.Fprintf(os.Stderr, "pipeline: %v\n", err)
		os.Exit(1)
	}

	ctx := ParseRunFlags(args)
	ctx.Pipeline = true
	ctx.DetectProbeIfNeeded()

	if err := ctx.Instruments.OpenAll(bgCtx()); err != nil {
		fmt.Fprintf(os.Stderr, "instruments: %v\n", err)
		os.Exit(1)
	}
	defer ctx.Instruments.CloseAll()

	if BoardRev != "" {
		if deviceRev := ctx.Instruments.DUTIdentifier.ReadBoardRev(); deviceRev != "" && deviceRev != BoardRev {
			fmt.Fprintf(os.Stderr, "BOARD REV MISMATCH: binary built for %q but device has %q\n", BoardRev, deviceRev)
			os.Exit(1)
		}
	}

	var runs []phaseRunResult
	allPass := true
	failedAt := -1

	for i, p := range phases {
		info := p.Info()

		if i > 0 {
			cleanupJLinkProcesses()
			ctx.Instruments.PhaseTeardown(bgCtx())
		}

		if len(info.AppHex()) > 0 {
			Init(PhaseConfig{
				ID: info.ID, Name: info.Name, FullName: info.FullName,
				Stage: info.Stage, BinaryName: binaryName,
			}, info.AppHex(), info.NetHex())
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
			Meta:        copyMeta(ctx.Meta),
			Instruments: ctx.Instruments,
		}

		result, err := p.Run(pctx)
		dur := time.Since(phaseStart)

		if info.ID == "provision" && err == nil && result != nil && result.Verdict() == "PASS" {
			if uid, ok := result.Meta["chip_uid"]; ok && uid != "" {
				ctx.PipelineChipUID = uid
			}
			if sn, ok := result.Meta["provision_serial"]; ok && sn != "" {
				ctx.PipelineSerial = sn
			}
			if rev, ok := result.Meta["board_rev"]; ok && rev != "" {
				ctx.PipelineBoardRev = rev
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
	}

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

	verdict := "PASS"
	if !allPass {
		verdict = "FAIL"
	}
	totalP, totalF, totalS := 0, 0, 0
	for _, r := range runs {
		if r.Result != nil {
			s := r.Result.Summary()
			totalP += s.Pass
			totalF += s.Fail
			totalS += s.Skip
		}
	}

	PrintVerdictBanner("Manufacturing", verdict, totalP, totalF, totalS, formatPipelineDuration(elapsed))

	for _, r := range runs {
		rv := "SKIP"
		if r.Result != nil {
			rv = r.Result.Verdict()
		}
		icon := map[string]string{"PASS": "P", "FAIL": "F", "SKIP": "S"}[rv]
		fmt.Printf("  [%s] %-20s %s  (%.1fs)\n", icon, r.Info.Name, rv, r.Duration.Seconds())
	}
	fmt.Println()

	runDir := savePipelineReportFromRuns(runs, ctx, verdict, elapsed)

	serial := ""
	if ctx.Identity != nil && ctx.Identity.Serial != "" {
		serial = ctx.Identity.Serial
	}
	reportPath := ""
	if runDir != "" {
		rp := filepath.Join(runDir, "report.html")
		if _, err := os.Stat(rp); err == nil {
			reportPath = rp
		}
		if reportPath == "" {
			rp = filepath.Join(runDir, "pipeline_report.html")
			if _, err := os.Stat(rp); err == nil {
				reportPath = rp
			}
		}
	}
	PrintNextSteps(verdict, runDir, reportPath, serial)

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

func savePipelineReportFromRuns(runs []phaseRunResult, ctx *RunContext, verdict string, elapsed time.Duration) string {
	p := GetProduct()
	now := time.Now().UTC()
	tsStr := now.Format("20060102-150405")

	deviceID := ctx.DutID
	serialNumber := ""
	if ctx.Identity != nil {
		if ctx.Identity.ChipUID != "" {
			deviceID = ctx.Identity.ChipUID
		}
		if ctx.Identity.Serial != "" {
			serialNumber = ctx.Identity.Serial
		}
	}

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

	stationTest := SetupResult("station_validate", "PASS",
		fmt.Sprintf("Station %s (%s) — %s", StationID, StationLocation, StationOperator), 0)
	stationTest.Phase = "Setup"
	stationTest.Group = "Setup > Setup"
	allTests = append(allTests, stationTest)
	totalP++
	phaseOrder = append(phaseOrder, PhaseOrderEntry{Name: "Setup", Groups: []string{"Setup"}})
	groupOrder = append(groupOrder, "Setup > Setup")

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

		if r.Result != nil && ctx != nil {
			if AppHash != "" {
				allFWHashes[r.Info.Name+" APP"] = AppHash
			}
			if NetHash != "" {
				allFWHashes[r.Info.Name+" NET"] = NetHash
			}
		}
	}

	mergeTest := TeardownResult("results_merge", "PASS",
		fmt.Sprintf("%d tests from %d phases merged", totalP+totalF+totalS, len(runs)), 0)
	mergeTest.Phase = "Teardown"
	mergeTest.Group = "Teardown > Teardown"
	allTests = append(allTests, mergeTest)
	totalP++
	phaseOrder = append(phaseOrder, PhaseOrderEntry{Name: "Teardown", Groups: []string{"Teardown"}})
	groupOrder = append(groupOrder, "Teardown > Teardown")

	machineInfo := GetMachineInfo()

	mergedResults := FCTResults{
		Timestamp: now.Format(time.RFC3339),
		Station: &StationMetadata{
			ID:          StationID,
			Location:    StationLocation,
			Operator:    StationOperator,
			Software:    StationVersionString(),
			Machine:     machineInfo,
			Instruments: ctx.Instruments.Describe(),
		},
		Results: allTests,
		Summary: FCTSummary{
			Pass: totalP, Fail: totalF, Skip: totalS,
			Total: totalP + totalF + totalS, Verdict: verdict,
		},
		GroupOrder: groupOrder,
		PhaseOrder: phaseOrder,
	}
	mergedJSON, _ := json.MarshalIndent(mergedResults, "", "  ")
	os.WriteFile(filepath.Join(runDir, "manufacturing_results.json"), mergedJSON, 0644)

	pipeHWIDs := ctx.ReadHWIDs()
	if pipeHWIDs.BoardRev == "" && ctx.PipelineBoardRev != "" {
		pipeHWIDs.BoardRev = ctx.PipelineBoardRev
	}
	if pipeHWIDs.BoardRev == "" && BoardRev != "" {
		pipeHWIDs.BoardRev = BoardRev
	}

	manifest := RunManifest{
		RunID:          runName,
		Timestamp:      now.Format(time.RFC3339),
		ProgramID:      ANFProgramID,
		Stage:          "manufacturing",
		Purpose:        "Manufacturing Pipeline",
		DeviceID:       deviceID,
		SerialNumber:   serialNumber,
		BoardRevision:  pipeHWIDs.BoardRev,
		HWIDs:          pipeHWIDs,
		Board:          ctx.Board,
		Firmware:       ProgramVersionString(),
		Host:           StationID,
		Operator:       StationOperator,
		Location:       StationLocation,
		Machine:        machineInfo,
		Instruments:    ctx.Instruments.Describe(),
		PartNumber:     p.PartNumber,
		ProductName:    p.Name,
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
		Subunits:       BuildSubunits(pipeHWIDs),
		Meta:           BuildMachineMeta(machineInfo, ctx.Instruments.Describe()),
	}
	manifestJSON, _ := json.MarshalIndent(manifest, "", "  ")
	os.WriteFile(filepath.Join(runDir, "manifest.json"), manifestJSON, 0644)

	fmt.Printf("\n  Merged report: %s (%d tests from %d phases)\n", runDir, len(allTests), len(runs))

	if err := GeneratePipelineReport(runDir); err != nil {
		fmt.Fprintf(os.Stderr, "  WARNING: pipeline report: %v\n", err)
	}

	GenerateANFReport(runDir)

	logData := StopLogCapture()
	logPath := ""
	if len(logData) > 0 {
		logPath = filepath.Join(runDir, "manufacturing_log.txt")
		os.WriteFile(logPath, logData, 0644)
	}

	if IsPlatformMode() && Platform() != nil && ANFStationUUID != "" {
		fmt.Println("\n  Uploading to platform via SDK...")
		opts := &anf.UploadRunOptions{
			ResultsPath: filepath.Join(runDir, "manufacturing_results.json"),
			LogPath:     logPath,
		}
		reportPath := filepath.Join(runDir, "manufacturing_report.html")
		if _, err := os.Stat(reportPath); err == nil {
			opts.ReportPath = reportPath
		}
		anfReportPath := filepath.Join(runDir, "anf_report.html")
		if _, err := os.Stat(anfReportPath); err == nil && opts.ReportPath == "" {
			opts.ReportPath = anfReportPath
		}
		run, err := Platform().UploadRun(context.Background(), ANFStationUUID, filepath.Join(runDir, "manifest.json"), opts)
		if err != nil {
			fmt.Fprintf(os.Stderr, "  WARNING: SDK upload failed: %v\n", err)
			fmt.Fprintf(os.Stderr, "  Falling back to legacy upload...\n")
			agePath, encErr := EncryptRunDir(runDir)
			if encErr != nil {
				fmt.Fprintf(os.Stderr, "  WARNING: encrypt failed: %v\n", encErr)
				return runDir
			}
			os.RemoveAll(runDir)
			if uploadErr := UploadFile(agePath, EffectiveBaseURL()+"/api/v1/upload", ANFToken); uploadErr != nil {
				fmt.Fprintf(os.Stderr, "  WARNING: legacy upload also failed: %v\n", uploadErr)
			}
		} else {
			fmt.Printf("  Uploaded: run %s — %s\n", run.RunID, run.Verdict)
			if run.HasLog {
				fmt.Println("  Log attached")
			}
		}
	} else if IsPlatformMode() {
		agePath, err := EncryptRunDir(runDir)
		if err != nil {
			fmt.Fprintf(os.Stderr, "  WARNING: encrypt failed: %v\n", err)
			return runDir
		}
		os.RemoveAll(runDir)
		if err := UploadFile(agePath, EffectiveBaseURL()+"/api/v1/upload", ANFToken); err != nil {
			fmt.Fprintf(os.Stderr, "  WARNING: upload failed: %v\n", err)
		}
	}
	return runDir
}

func multiInfoV2(binaryName string, phases []Phase) {
	fmt.Printf("%s — %s Manufacturing Station\n", binaryName, productShortName())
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
		appKB := len(info.AppHex()) / 1024
		netKB := len(info.NetHex()) / 1024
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
	name := productShortName()
	fmt.Printf(`%s — %s %s
Station: %s

Usage:
  %s <command> [options]

Commands:
  run         Full pipeline: flash → test → encrypt → upload
  upload      Upload encrypted .age run to server
  config      Show config file location, search paths, and settings
  describe    Show embedded firmware details
  doctor      Check prerequisites + scan instruments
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
  --only <groups>       Run only these test groups (comma-separated)
  --skip <groups>       Skip these test groups (comma-separated)

`, bin, name, info.FullName, sid, bin)

	fmt.Printf(`Examples:
  %s run                                 # auto-detect all instruments
  %s run --phone                         # use Android phone for BLE + speaker + camera
  %s run --programmer jlink:69730329     # specific J-Link probe
  %s run --ble native --speaker native   # Mac-only (host BLE + speakers)
  %s run --no-flash                      # skip flash, test only
  %s doctor                              # scan all instruments
`, bin, bin, bin, bin, bin, bin)
}

func printMultiUsageV2(binaryName string, phases []Phase) {
	phaseNames := make([]string, len(phases))
	for i, p := range phases {
		phaseNames[i] = p.Info().Name
	}
	pipelineStr := strings.Join(phaseNames, " → ")
	name := productShortName()

	sid := StationID
	if sid == "" {
		sid = "(NOT SET)"
	}

	fmt.Printf(`%s — %s Manufacturing Station
Station: %s | Version: %s

Usage:
  %s <phase> <command> [options]    Run a single phase
  %s run [options]                  Run all phases: %s
  %s config                         Show config file and settings
  %s doctor                         Check all prerequisites
  %s describe                       Show all embedded firmware
  %s info                           Station identity + security config
  %s version                        Print version

Phases:
`, binaryName, name, sid, VersionString(),
		binaryName, binaryName, pipelineStr,
		binaryName, binaryName, binaryName, binaryName, binaryName)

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

func VersionString() string {
	if Version != "" {
		return "v" + Version
	}
	return "dev"
}

func PrintInfo() {
	bm := GetBuildManifest()

	fmt.Println("Station Identity:")
	fmt.Printf("  ID:       %s\n", bm.StationID)
	fmt.Printf("  Location: %s\n", bm.Location)
	fmt.Printf("  Operator: %s\n", bm.Operator)
	fmt.Printf("  Version:  %s\n", VersionString())
	fmt.Printf("  Git:      %s\n", bm.GitSHA)
	fmt.Println()

	fmt.Println("Build Mode:")
	if IsPlatformMode() {
		fmt.Println("  Mode:     Platform (factory deployment)")
		fmt.Printf("  Base URL: %s\n", EffectiveBaseURL())
		if ANFProgramID != "" {
			fmt.Printf("  Program:  %s\n", ANFProgramID)
		}
		if ANFPublicKey != "" {
			pk := ANFPublicKey
			if len(pk) > 20 {
				pk = pk[:20] + "..."
			}
			fmt.Printf("  Encrypt:  age (X25519) — %s\n", pk)
		}
	} else {
		fmt.Println("  Mode:     Local (development)")
		fmt.Println("  Encrypt:  disabled")
		fmt.Println("  Upload:   disabled")
	}
}

func copyMeta(src map[string]string) map[string]string {
	dst := make(map[string]string, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}
