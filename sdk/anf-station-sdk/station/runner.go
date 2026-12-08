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

func RegisterCommand(name string, fn CommandFunc) { commandHooks[name] = fn }
func RegisterDoctorHook(fn DoctorFunc)            { doctorHook = fn }
func RegisterTuneHook(fn TuneFunc)                { tuneHook = fn }

func bgCtx() context.Context { return context.Background() }

func RunSingle(phase Phase) {
	info := phase.Info()
	for i, arg := range os.Args {
		if arg == "--config" && i+1 < len(os.Args) {
			ConfigOverride = os.Args[i+1]
			break
		}
	}
	InitViper()
	ValidatePlatformVars()

	Init(ProgramConfig{
		ID: info.ID, Name: info.Name, FullName: info.FullName,
		Stage: info.Stage, Purpose: info.Purpose, BinaryName: info.BinaryName,
	}, info.AppHex(), info.NetHex())
	RegisterPhaseForDescribe(phase)

	if len(info.GoldenJSON()) > 0 {
		if err := VerifyGoldenManifest(info.GoldenJSON(), info.AppHex(), info.NetHex()); err != nil {
			FatalExit("GOLDEN INTEGRITY ERROR: %v\n", err)
		}
	}

	if err := VerifyEmbeddedAssets(); err != nil {
		FatalExit("INTEGRITY ERROR: %v\n", err)
	}

	if len(os.Args) < 2 {
		printSingleUsage(info)
		os.Exit(2)
	}

	cmd := os.Args[1]
	args := os.Args[2:]

	if hook, ok := commandHooks[cmd]; ok {
		if err := hook(args); err != nil {
			FatalExit("%s: %v\n", cmd, err)
		}
		return
	}

	switch cmd {
	case "tune":
		if tuneHook != nil {
			tuneHook(phase, args)
		} else {
			FatalExit("tune: not registered -- import the phase's tune package\n")
		}
	case "run":
		StartLogCapture()
		ctx := ParseRunFlags(args)
		if err := ctx.Instruments.OpenAll(bgCtx()); err != nil {
			FatalExit("instruments: %v\n", err)
		}
		defer ctx.Instruments.CloseAll()
		if err := ctx.Instruments.CheckCapabilities(info.Capabilities); err != nil {
			FatalExit("%v\n", err)
		}
		if BoardRev != "" && info.ID != "provision" {
			if deviceRev := ctx.Instruments.DUTIdentifier.ReadBoardRev(); deviceRev != "" && deviceRev != BoardRev {
				FatalExit("BOARD REV MISMATCH: binary built for %q but device has %q\n", BoardRev, deviceRev)
			}
		}
		err := phase.Run(ctx)
		if err != nil {
			fmt.Printf("run: %v\n", err)
		}
		WriteAndUploadResult(ctx, phase)
		if err != nil {
			os.Exit(1)
		}
	case "upload":
		if err := CmdUpload(args); err != nil {
			FatalExit("upload: %v\n", err)
		}
	case "transcribe":
		if err := CmdTranscribe(args); err != nil {
			FatalExit("transcribe: %v\n", err)
		}
	case "play-audio":
		if err := CmdPlayAudio(args); err != nil {
			FatalExit("play-audio: %v\n", err)
		}
	case "stop-audio":
		if err := CmdStopAudio(); err != nil {
			FatalExit("stop-audio: %v\n", err)
		}
	case "ports":
		if err := CmdPorts(); err != nil {
			FatalExit("ports: %v\n", err)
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
		fmt.Printf("unknown command: %s\n\n", cmd)
		printSingleUsage(info)
		os.Exit(2)
	}
}

func ParseRunFlags(args []string) *RunContext {
	fs := pflag.NewFlagSet("run", pflag.ExitOnError)

	fs.String("programmer", "", "Programmer -- jlink, jlink:<serial>")
	fs.String("ble", "", "BLE host -- native, android:http, android:http:<port>")
	fs.String("speaker", "", "Speaker -- native, android:adb, android:adb:<serial>")
	fs.String("camera", "", "Camera -- android:http, android:http:<port>")
	fs.String("power", "", "Power profiler -- ppk2, ppk2:<serial>, none")
	fs.String("uart", "", "UART port -- COM48, /dev/ttyUSB0, /dev/tty.usbserial-*")
	fs.String("phone", "", "Android phone serial -- shorthand for --ble android:http --speaker android:adb --camera android:http")

	fs.String("dut-id", "", "Device under test ID")
	fs.String("board", "", "Board name")
	fs.String("output", "", "Output directory")
	fs.Int("timeout", 0, "Test timeout in seconds")
	fs.Int("baud", 0, "UART baud rate")
	fs.Bool("no-flash", false, "Skip flash step")
	fs.Bool("preserve-uicr", false, "Preserve UICR during flash")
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
	viper.BindPFlag("instruments.uart", fs.Lookup("uart"))
	viper.BindPFlag("instruments.phone", fs.Lookup("phone"))
	viper.BindPFlag("instruments.baud", fs.Lookup("baud"))
	viper.BindPFlag("run.dut_id", fs.Lookup("dut-id"))
	viper.BindPFlag("run.board", fs.Lookup("board"))
	viper.BindPFlag("run.output", fs.Lookup("output"))
	viper.BindPFlag("run.timeout", fs.Lookup("timeout"))
	viper.BindPFlag("run.no_flash", fs.Lookup("no-flash"))
	viper.BindPFlag("run.preserve_uicr", fs.Lookup("preserve-uicr"))
	viper.BindPFlag("run.continue_on_fail", fs.Lookup("continue-on-fail"))
	viper.BindPFlag("run.server", fs.Lookup("server"))
	viper.BindPFlag("run.fw_version", fs.Lookup("fw-version"))
	viper.BindPFlag("run.verbose", fs.Lookup("verbose"))

	return ConfigToRunContext(fs)
}

func WriteAndUploadResult(ctx *RunContext, phase Phase) {
	info := phase.Info()
	meta := phase.TestMeta()
	results := phase.TestResults()
	summary := phase.Summary()

	if ctx.RunDir == "" {
		if err := ctx.CreateRunDir(info.ID); err != nil {
			fmt.Fprintf(os.Stderr, "  cannot create run dir: %v\n", err)
			return
		}
	}

	p := GetProduct()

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
		if id, ok := meta["device_id"]; ok && id != "" {
			deviceID = id
		}
	}
	if sn, ok := meta["provision_serial"]; ok && sn != "" {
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

	runData := RunResults{
		Timestamp: time.Now().UTC().Format(time.RFC3339),
		Station: &StationMetadata{
			ID:          StationID,
			Location:    StationLocation,
			Operator:    StationOperator,
			Software:    StationVersionString(),
			Machine:     machineInfo,
			Instruments: ctx.Instruments.Describe(),
		},
		Results:    results,
		Summary:    summary,
		GroupOrder: phase.GroupOrder(),
	}
	runJSON, _ := json.MarshalIndent(runData, "", "  ")
	resultsFile := fmt.Sprintf("%s_results.json", info.ID)
	os.WriteFile(filepath.Join(ctx.RunDir, resultsFile), runJSON, 0644)

	var elapsed float64
	for _, r := range results {
		elapsed += float64(r.DurationMs) / 1000.0
	}

	logFile := ""
	if !ctx.Pipeline {
		logData := StopLogCapture()
		if len(logData) > 0 && ctx.RunDir != "" {
			prog := ActiveProgram()
			logName := "run_log.txt"
			if prog.Stage != "" {
				logName = prog.Stage + "_log.txt"
			}
			logFile = logName
			os.WriteFile(filepath.Join(ctx.RunDir, logName), logData, 0644)
		}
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
		LogFile:        logFile,
		Gates:          map[string]Gate{info.Stage: {Verdict: summary.Verdict}},
		FirmwareHashes: BuildFirmwareHashes(),
		Subunits:       BuildSubunits(hwIDs),
		Meta:           MergeMeta(meta, BuildMachineMeta(machineInfo, ctx.Instruments.Describe())),
	}

	{
		prog := ActiveProgram()
		logName := "run_log.txt"
		if prog.Stage != "" {
			logName = prog.Stage + "_log.txt"
		}
		manifest.LogFile = logName
	}

	manifestJSON, _ := json.MarshalIndent(manifest, "", "  ")
	os.WriteFile(filepath.Join(ctx.RunDir, "manifest.json"), manifestJSON, 0644)

	PrintVerdictBanner(info.Name, summary.Verdict, summary.Pass, summary.Fail, summary.Skip,
		fmt.Sprintf("%.1fs", elapsed))

	for _, r := range results {
		icon := map[string]string{"PASS": "P", "FAIL": "F", "SKIP": "S"}[r.Verdict]
		if icon == "" {
			icon = "?"
		}
		if ctx.Verbose {
			detail := formatResultDetail(r)
			if detail != "" {
				fmt.Printf("  [%s] %-25s  %s\n", icon, r.TestID, detail)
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

	logPath := ""
	if logFile != "" {
		logPath = filepath.Join(ctx.RunDir, logFile)
	}

	if !ctx.NoUpload && Platform() != nil && ANFPublicKey != "" {
		fmt.Println("\nEncrypting and uploading to platform...")
		result, err := Platform().EncryptAndUpload(context.Background(), ctx.RunDir, ANFPublicKey)
		if err != nil {
			fmt.Fprintf(os.Stderr, "  encrypt+upload failed: %v\n", err)
			fmt.Println("  (run dir preserved for manual upload)")
		} else {
			fmt.Printf("  Uploaded: run %s -- %s\n", result.RunID, result.Status)
			if result.ReportURL != "" {
				fmt.Printf("  Report: %s\n", result.ReportURL)
			}
		}
	} else if !ctx.NoUpload && Platform() != nil && ANFStationUUID != "" {
		fmt.Println("\nUploading to platform (unencrypted)...")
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
			fmt.Printf("  Uploaded: run %s -- %s\n", run.RunID, run.Verdict)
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

type PhaseRunResult struct {
	Phase    Phase
	Duration time.Duration
	Error    error
}

func SavePipelineReport(runs []PhaseRunResult, ctx *RunContext, verdict string, elapsed time.Duration) string {
	ctx.Pipeline = true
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
		meta := r.Phase.TestMeta()
		if uid, ok := meta["chip_uid"]; ok && uid != "" {
			deviceID = uid
		} else if id, ok := meta["device_id"]; ok && id != "" && deviceID == ctx.DutID {
			deviceID = id
		}
		if sn, ok := meta["provision_serial"]; ok && sn != "" {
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
		fmt.Sprintf("Station %s (%s) -- %s", StationID, StationLocation, StationOperator), 0)
	stationTest.Phase = "Setup"
	stationTest.Group = "Setup > Setup"
	allTests = append(allTests, stationTest)
	totalP++

	setupGroups := []string{"Setup"}
	if len(ctx.PipelineExtra) > 0 {
		seenGroups := map[string]bool{"Setup": true}
		for _, t := range ctx.PipelineExtra {
			allTests = append(allTests, t)
			totalP++
			bare := t.Group
			if parts := strings.SplitN(t.Group, " > ", 2); len(parts) == 2 {
				bare = parts[1]
			}
			if !seenGroups[bare] {
				setupGroups = append(setupGroups, bare)
				seenGroups[bare] = true
			}
		}
	}
	phaseOrder = append(phaseOrder, PhaseOrderEntry{Name: "Setup", Groups: setupGroups})
	for _, g := range setupGroups {
		groupOrder = append(groupOrder, "Setup > "+g)
	}

	for _, r := range runs {
		info := r.Phase.Info()
		results := r.Phase.TestResults()
		hasResults := len(results) > 0

		phaseVerdict := "SKIP"
		if hasResults {
			phaseVerdict = r.Phase.Verdict()
		}
		gates[info.Stage] = Gate{Verdict: phaseVerdict}

		if !hasResults {
			detail := "skipped"
			if r.Error != nil {
				detail = r.Error.Error()
			}
			allTests = append(allTests, TestResult{
				TestID: info.ID + "_skipped", Verdict: "SKIP",
				Phase: info.Name, Group: info.Name + " > Tests", Detail: detail,
			})
			totalS++
			phaseOrder = append(phaseOrder, PhaseOrderEntry{Name: info.Name, Groups: []string{"Tests"}})
			groupOrder = append(groupOrder, info.Name+" > Tests")
			continue
		}

		seen := map[string]bool{}
		var groups []string
		for _, g := range r.Phase.GroupOrder() {
			if !seen[g] {
				groups = append(groups, g)
				seen[g] = true
			}
		}

		for _, t := range results {
			if t.Phase == "" {
				t.Phase = info.Name
			}
			if t.Group == "" {
				t.Group = info.Name + " > Tests"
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
			allTests = append(allTests, t)
		}
		phaseOrder = append(phaseOrder, PhaseOrderEntry{Name: info.Name, Groups: groups})
		groupOrder = append(groupOrder, groups...)

		if hasResults && ctx != nil {
			if AppHash != "" {
				allFWHashes[info.Name+" APP"] = AppHash
			}
			if NetHash != "" {
				allFWHashes[info.Name+" NET"] = NetHash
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

	mergedResults := RunResults{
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
		Summary: RunSummary{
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

	logData := StopLogCapture()
	logFile := ""
	logPath := ""
	if len(logData) > 0 {
		logFile = "manufacturing_log.txt"
		logPath = filepath.Join(runDir, logFile)
		os.WriteFile(logPath, logData, 0644)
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
		LogFile:        logFile,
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

	if Platform() != nil && ANFPublicKey != "" {
		fmt.Println("\n  Encrypting and uploading to platform...")
		result, err := Platform().EncryptAndUpload(context.Background(), runDir, ANFPublicKey)
		if err != nil {
			fmt.Fprintf(os.Stderr, "  WARNING: encrypt+upload failed: %v\n", err)
			fmt.Println("  (run dir preserved for manual upload)")
		} else {
			fmt.Printf("  Uploaded: run %s -- %s\n", result.RunID, result.Status)
			if result.ReportURL != "" {
				fmt.Printf("  Report: %s\n", result.ReportURL)
			}
		}
	} else if Platform() != nil && ANFStationUUID != "" {
		fmt.Println("\n  Uploading to platform (unencrypted)...")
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
			fmt.Fprintf(os.Stderr, "  WARNING: upload failed: %v\n", err)
			fmt.Println("  (run dir preserved for manual upload)")
		} else {
			fmt.Printf("  Uploaded: run %s -- %s\n", run.RunID, run.Verdict)
		}
	}
	return runDir
}

func printSingleUsage(info PhaseInfo) {
	sid := StationID
	if sid == "" {
		sid = "(NOT SET)"
	}
	bin := info.BinaryName
	name := productShortName()
	fmt.Printf(`%s -- %s %s
Station: %s

Usage:
  %s <command> [options]

Commands:
  run         Full pipeline: flash -> test -> encrypt -> upload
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

func CleanupJLinkProcesses() {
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
	if HasCredentials() {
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
			fmt.Printf("  Encrypt:  age (X25519) -- %s\n", pk)
		}
	} else {
		fmt.Println("  Mode:     Local (development)")
		fmt.Println("  Encrypt:  disabled")
		fmt.Println("  Upload:   disabled")
	}
}

func CopyMeta(src map[string]string) map[string]string {
	dst := make(map[string]string, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}
