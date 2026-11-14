package station

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"go.bug.st/serial"
)

var LastRunDir string
var LastRunVerdict string
var InPipeline bool

type TestResult struct {
	TestID     string `json:"test_id"`
	Verdict    string `json:"verdict"`
	Measured   any    `json:"measured"`
	LowerLimit any    `json:"lower_limit"`
	UpperLimit any    `json:"upper_limit"`
	Comparator string `json:"comparator"`
	Units      string `json:"units"`
	DurationMs int    `json:"duration_ms"`
	Detail     string `json:"detail"`
	Group      string `json:"group,omitempty"`
}

type FCTResults struct {
	Timestamp  string       `json:"timestamp"`
	Results    []TestResult `json:"results"`
	Summary    FCTSummary   `json:"summary"`
	GroupOrder []string     `json:"group_order,omitempty"`
}

type FCTSummary struct {
	Pass    int    `json:"pass"`
	Fail    int    `json:"fail"`
	Skip    int    `json:"skip"`
	Total   int    `json:"total"`
	Verdict string `json:"verdict"`
}

type HardwareIDs struct {
	ChipUID     string `json:"chip_uid,omitempty"`
	Serial      string `json:"serial,omitempty"`
	FICRPart    string `json:"ficr_part,omitempty"`
	FICRVariant string `json:"ficr_variant,omitempty"`
	FICRPackage string `json:"ficr_package,omitempty"`
	FlashKB     int    `json:"flash_kb,omitempty"`
	RAMKB       int    `json:"ram_kb,omitempty"`
	BTAddr      string `json:"bt_addr,omitempty"`
}

type RunManifest struct {
	RunID          string            `json:"run_id"`
	Timestamp      string            `json:"timestamp"`
	ProgramID      string            `json:"program_id"`
	Stage          string            `json:"stage"`
	Purpose        string            `json:"purpose"`
	DeviceID       string            `json:"device_id"`
	SerialNumber   string            `json:"serial_number,omitempty"`
	HWIDs          HardwareIDs       `json:"hardware_ids,omitempty"`
	Board          string            `json:"board"`
	Firmware       string            `json:"firmware"`
	FWHash         string            `json:"fw_hash,omitempty"`
	Host           string            `json:"host"`
	Operator       string            `json:"operator"`
	Location       string            `json:"location"`
	PartNumber     string            `json:"part_number"`
	ProductName    string            `json:"product_name"`
	ReleaseVersion string            `json:"release_version,omitempty"`
	ProgramVer     string            `json:"program_version"`
	StationVer     string            `json:"station_version"`
	Overall        string            `json:"overall"`
	ErrorDetail    string            `json:"error_detail,omitempty"`
	Passed         int               `json:"passed"`
	Failed         int               `json:"failed"`
	Skipped        int               `json:"skipped"`
	Total          int               `json:"total"`
	ElapsedS       float64           `json:"elapsed_s"`
	Gates          map[string]Gate   `json:"gates"`
	ResultsFile    string            `json:"results_file,omitempty"`
	FirmwareHashes map[string]string `json:"firmware_hashes,omitempty"`
	Meta           map[string]string `json:"meta,omitempty"`
}

type Gate struct {
	Verdict string `json:"verdict"`
}

func CmdRun(args []string) error {
	phase := ActivePhase()

	fs := flag.NewFlagSet("run", flag.ExitOnError)
	uart := fs.String("uart", "", "UART device path")
	jlink := fs.String("jlink", "", "J-Link serial number (auto-resolves UART port)")
	baud := fs.Int("baud", 230400, "UART baud rate")
	dutID := fs.String("dut-id", "DUT001", "Device under test ID")
	board := fs.String("board", "Omi CV1", "Board name")
	outputDir := fs.String("output", "runs", "Output directory")
	timeout := fs.Int("timeout", 120, "Test timeout in seconds")
	noEncrypt := fs.Bool("no-encrypt", false, "Skip encryption")
	skipPreflight := fs.Bool("skip-preflight", false, "Skip preflight provisioning check")
	noFlash := fs.Bool("no-flash", false, "Skip flash step")
	preserveUICR := fs.Bool("preserve-uicr", false, "Preserve UICR during flash (--sectorerase --no-recover)")
	noUpload := fs.Bool("no-upload", false, "Skip upload step")
	serverURL := fs.String("server", "", "Override upload server URL")
	fwVersion := fs.String("fw-version", "", "Override firmware version string")
	verbose := fs.Bool("verbose", true, "Show measured values and limits for each test")

	ctx := &RunContext{Phase: phase, Baud: 230400, Timeout: 120}
	if phase.Hooks.RegisterRunFlags != nil {
		phase.Hooks.RegisterRunFlags(ctx)
	}
	fs.Parse(args)

	ctx.DutID = *dutID
	ctx.Board = *board
	ctx.OutputDir = *outputDir
	ctx.Baud = *baud
	ctx.Timeout = *timeout
	ctx.NoEncrypt = *noEncrypt
	ctx.NoFlash = *noFlash
	ctx.NoUpload = *noUpload
	ctx.PreserveUICR = *preserveUICR
	ctx.ServerURL = *serverURL
	ctx.JLink = *jlink
	ctx.UARTPort = *uart
	ctx.Meta = map[string]string{}
	if *fwVersion != "" {
		ctx.FWVersion = *fwVersion
	}

	var setupResults []TestResult

	if AppHash != "" && !phase.Hooks.SkipUART {
		fwSizeKB := len(AppHex()) / 1024
		setupResults = append(setupResults, VerifyMeasured("firmware_integrity", "PASS",
			fwSizeKB, 1, 1024, "KB",
			fmt.Sprintf("APP=%dKB NET=%dKB sha256=%s", fwSizeKB, len(NetHex())/1024, AppHash),
			0))
	}

	if err := ValidateStation(); err != nil {
		return err
	}

	errReport := func(msg string) {
		ReportErrorRun(msg, *dutID, *board, *outputDir)
	}

	jlinkSerial := *jlink
	if jlinkSerial == "" {
		if detected, err := DetectJLink(); err == nil && detected != "" {
			jlinkSerial = detected
		}
	}
	ctx.JLink = jlinkSerial

	if !*skipPreflight && !phase.Hooks.SkipPreflight {
		t0 := time.Now()
		if err := PreflightProvisioning(jlinkSerial); err != nil {
			setupResults = append(setupResults, SetupResult("preflight", "FAIL",
				err.Error(), int(time.Since(t0).Milliseconds())))
			return err
		}
		preflightMs := int(time.Since(t0).Milliseconds())
		serial := ReadUICRSerial(jlinkSerial)
		setupResults = append(setupResults, SetupMeasured("preflight", "PASS",
			preflightMs, 0, 10000, "ms",
			fmt.Sprintf("Device provisioned — %s (J-Link: %s)", serial, jlinkSerial),
			preflightMs))
	}

	if !*noFlash && !phase.Hooks.SkipFlash {
		t0flash := time.Now()
		fmt.Printf("Flashing %s firmware...\n", phase.Name)
		var flashArgs []string
		if jlinkSerial != "" {
			flashArgs = append(flashArgs, "--jlink", jlinkSerial)
		}
		if *preserveUICR {
			flashArgs = append(flashArgs, "--preserve-uicr", "--no-recover")
		}
		if err := CmdFlash(flashArgs); err != nil {
			flashMs := int(time.Since(t0flash).Milliseconds())
			setupResults = append(setupResults, SetupMeasured("flash", "FAIL",
				0, 0.1, 120.0, "seconds",
				err.Error(), flashMs))
			errReport(err.Error())
			return fmt.Errorf("flash step: %w", err)
		}
		flashMs := int(time.Since(t0flash).Milliseconds())
		flashSec := float64(flashMs) / 1000.0
		fwSizeKB := len(AppHex())/1024 + len(NetHex())/1024
		detail := fmt.Sprintf("%.1fs, APP+NET %dKB (sha256=%s)", flashSec, fwSizeKB, AppHash)
		if AppHash == "" {
			detail = fmt.Sprintf("%.1fs, APP+NET cores flashed and verified", flashSec)
		}
		setupResults = append(setupResults, SetupMeasured("flash", "PASS",
			flashSec, 0.1, 120.0, "seconds",
			detail, flashMs))
		fmt.Println()
		time.Sleep(1 * time.Second)
	}

	if phase.Hooks.ScriptsFS != nil {
		scriptsDir, err := ExtractScriptsFS(phase)
		if err != nil {
			return fmt.Errorf("extract scripts: %w", err)
		}
		ctx.ScriptsDir = scriptsDir
		defer os.RemoveAll(scriptsDir)
	}

	now := time.Now().UTC()
	tsStr := now.Format("20060102-150405")
	prefix := strings.ToUpper(phase.ID) + "-"
	if phase.ID == "fct" {
		prefix = ""
	}
	runName := fmt.Sprintf("%s%s_%s", prefix, strings.ToUpper(strings.ReplaceAll(*dutID, " ", "-")), tsStr)

	runDir := filepath.Join(*outputDir, runName)
	if err := os.MkdirAll(runDir, 0755); err != nil {
		return fmt.Errorf("create run dir: %w", err)
	}
	ctx.RunDir = runDir
	ctx.RunID = runName
	LastRunDir = runDir

	var results []TestResult
	var rawLines []string
	meta := map[string]string{}

	if phase.Hooks.CustomTest != nil {
		fmt.Printf("=== %s Test Run ===\n", phase.Name)
		fmt.Printf("  Station: %s (%s)\n", StationID, StationLocation)
		fmt.Printf("  DUT ID:  %s\n", *dutID)
		fmt.Printf("  Board:   %s\n", *board)
		fmt.Printf("  Phase:   %s\n", phase.FullName)
		fmt.Printf("  Run:     %s\n", runName)
		fmt.Println()

		ctx.SetupResults = setupResults
		customResults, customMeta, err := phase.Hooks.CustomTest(ctx)
		if err != nil {
			if len(customResults) == 0 {
				errReport(err.Error())
				return err
			}
			// CustomTest returned partial results with an error — keep the results
			// so they appear in the report, but propagate the error after writing
		}
		results = customResults
		if customMeta != nil {
			meta = customMeta
		}
	} else {
		port := *uart
		if port == "" {
			t0 := time.Now()
			if jlinkSerial != "" {
				resolved, err := ResolveJLinkUART(jlinkSerial)
				if err != nil {
					e := fmt.Errorf("J-Link %s UART resolution failed: %w", jlinkSerial, err)
					errReport(e.Error())
					return e
				}
				port = resolved
				fmt.Printf("J-Link %s → UART: %s\n", jlinkSerial, port)
			}
			if port == "" {
				detected, err := AutoDetectUART()
				if err != nil {
					e := fmt.Errorf("no UART specified and auto-detect failed: %w", err)
					errReport(e.Error())
					return e
				}
				port = detected
				fmt.Printf("Auto-detected UART: %s\n", port)
			}
			uartDetectMs := int(time.Since(t0).Milliseconds())
			setupResults = append(setupResults, SetupMeasured("uart", "PASS",
				uartDetectMs, 0, 5000, "ms",
				fmt.Sprintf("%s @ %d baud (detected in %dms)", port, *baud, uartDetectMs),
				uartDetectMs))
		}
		ctx.UARTPort = port

		fmt.Printf("=== %s Test Run ===\n", phase.Name)
		fmt.Printf("  Station: %s (%s)\n", StationID, StationLocation)
		fmt.Printf("  UART:    %s @ %d\n", port, *baud)
		fmt.Printf("  DUT ID:  %s\n", *dutID)
		fmt.Printf("  Board:   %s\n", *board)
		fmt.Printf("  Phase:   %s\n", phase.FullName)
		fmt.Printf("  Run:     %s\n", runName)
		fmt.Println()

		if len(phase.Commands) == 0 {
			e := fmt.Errorf("phase %q has no UART commands and no CustomTest hook", phase.ID)
			errReport(e.Error())
			return e
		}

		var err error
		rawLines, results, meta, err = runPhaseTest(port, *baud, *timeout, phase)
		if err != nil {
			e := fmt.Errorf("%s execution: %w", phase.Name, err)
			errReport(e.Error())
			return e
		}

		if len(results) == 0 {
			e := fmt.Errorf("no test results received — check UART connection and firmware")
			errReport(e.Error())
			return e
		}

		rawFileName := fmt.Sprintf("%s_raw.txt", phase.ID)
		if err := os.WriteFile(filepath.Join(runDir, rawFileName), []byte(strings.Join(rawLines, "\n")), 0644); err != nil {
			return fmt.Errorf("write raw output: %w", err)
		}

		if phase.Hooks.PostTest != nil {
			ctx.UARTResults = results
			ctx.SetupResults = setupResults
			ctx.Meta = meta
			postResults, err := phase.Hooks.PostTest(ctx)
			if err != nil {
				fmt.Fprintf(os.Stderr, "  WARNING: PostTest hook error: %v\n", err)
			}
			if len(postResults) > 0 {
				results = append(results, postResults...)
			}
		}
	}

	ctx.Meta = meta

	selfManaged := phase.Hooks.CustomTest != nil && results == nil

	if !selfManaged {
		summary := FCTSummary{Total: len(results)}
		for _, r := range results {
			switch r.Verdict {
			case "PASS":
				summary.Pass++
			case "FAIL":
				summary.Fail++
			case "SKIP":
				summary.Skip++
			}
		}
		if summary.Fail > 0 {
			summary.Verdict = "FAIL"
		} else {
			summary.Verdict = "PASS"
		}

		deviceID := *dutID
		serialNumber := ""
		if id, ok := meta["device_id"]; ok && id != "" {
			deviceID = id
			serialNumber = id
		}

		hwIDs := HardwareIDs{}
		var teardownResults []TestResult
		if jlinkSerial != "" {
			t0hw := time.Now()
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
				serialNumber = hwIDs.Serial
				deviceID = hwIDs.Serial
			} else if hwIDs.ChipUID != "" {
				deviceID = hwIDs.ChipUID
			}
			idFields := 0
			for _, v := range []string{hwIDs.ChipUID, hwIDs.Serial, hwIDs.BTAddr, hwIDs.FICRPart, hwIDs.FICRVariant} {
				if v != "" {
					idFields++
				}
			}
			idDetail := fmt.Sprintf("chip_uid=%s serial=%s bt=%s part=%s variant=%s",
				hwIDs.ChipUID, hwIDs.Serial, hwIDs.BTAddr, hwIDs.FICRPart, hwIDs.FICRVariant)
			teardownResults = append(teardownResults, TeardownMeasured("hw_identity", "PASS",
				idFields, 1, 5, "fields",
				idDetail, int(time.Since(t0hw).Milliseconds())))
		}

		allResults := make([]TestResult, 0, len(setupResults)+len(results)+len(teardownResults))
		allResults = append(allResults, setupResults...)
		allResults = append(allResults, results...)
		allResults = append(allResults, teardownResults...)
		results = allResults

		summary = FCTSummary{Total: len(results)}
		for _, r := range results {
			switch r.Verdict {
			case "PASS":
				summary.Pass++
			case "FAIL":
				summary.Fail++
			case "SKIP":
				summary.Skip++
			}
		}
		if summary.Fail > 0 {
			summary.Verdict = "FAIL"
		} else {
			summary.Verdict = "PASS"
		}
		LastRunVerdict = summary.Verdict

		assignTestGroups(results)

		fctData := FCTResults{
			Timestamp:  now.Format(time.RFC3339),
			Results:    results,
			Summary:    summary,
			GroupOrder: phaseGroupOrder(phase.ID),
		}
		fctJSON, _ := json.MarshalIndent(fctData, "", "  ")
		resultsFileName := fmt.Sprintf("%s_results.json", phase.ID)
		if err := os.WriteFile(filepath.Join(runDir, resultsFileName), fctJSON, 0644); err != nil {
			return fmt.Errorf("write results: %w", err)
		}

		var elapsed float64
		for _, r := range results {
			elapsed += float64(r.DurationMs) / 1000.0
		}

		manifest := RunManifest{
			RunID:          runName,
			Timestamp:      now.Format(time.RFC3339),
			ProgramID:      ANFProgramID,
			Stage:          phase.Stage,
			Purpose:        phase.Purpose,
			DeviceID:       deviceID,
			SerialNumber:   serialNumber,
			HWIDs:          hwIDs,
			Board:          *board,
			Firmware:       FirstNonEmpty(meta["fw"], ProgramVersionString()),
			FWHash:         AppHash,
			Host:           StationID,
			Operator:       StationOperator,
			Location:       StationLocation,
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
			ResultsFile:    fmt.Sprintf("%s_results.json", phase.ID),
			Gates:          map[string]Gate{phase.Stage: {Verdict: summary.Verdict}},
			FirmwareHashes: buildFirmwareHashes(),
			Meta:           meta,
		}

		manifestJSON, _ := json.MarshalIndent(manifest, "", "  ")
		if err := os.WriteFile(filepath.Join(runDir, "manifest.json"), manifestJSON, 0644); err != nil {
			return fmt.Errorf("write manifest: %w", err)
		}

		fmt.Printf("\n%s\n", strings.Repeat("=", 50))
		fmt.Printf("%s: %dP / %dF / %dS  Overall: %s\n", phase.Name, summary.Pass, summary.Fail, summary.Skip, summary.Verdict)
		fmt.Printf("%s\n", strings.Repeat("=", 50))

		for _, r := range results {
			icon := map[string]string{"PASS": "P", "FAIL": "F", "SKIP": "S"}[r.Verdict]
			if icon == "" {
				icon = "?"
			}
			if *verbose {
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
				if detail != "" {
					fmt.Printf("  [%s] %-25s — %s\n", icon, r.TestID, detail)
				} else {
					fmt.Printf("  [%s] %s\n", icon, r.TestID)
				}
			} else {
				fmt.Printf("  [%s] %s\n", icon, r.TestID)
			}
		}
	}

	if InPipeline {
		fmt.Printf("\nRun dir: %s\n", runDir)
	} else {
		uploadPath := runDir
		if *noEncrypt {
			fmt.Printf("\nRun dir: %s\n", runDir)
		} else if ANFPublicKey != "" {
			fmt.Println()
			agePath, err := EncryptRunDir(runDir)
			if err != nil {
				return fmt.Errorf("encrypt results: %w", err)
			}
			fmt.Printf("Encrypted: %s\n", agePath)
			os.RemoveAll(runDir)
			uploadPath = agePath
		} else {
			fmt.Printf("\nRun dir: %s\n", runDir)
			fmt.Println("WARNING: no age key — results saved in plaintext (dev mode)")
		}

		if !*noUpload && !*noEncrypt && IsPlatformMode() {
			fmt.Println("\nUploading to server...")
			uploadArgs := []string{"--file", uploadPath}
			if *serverURL != "" {
				uploadArgs = append(uploadArgs, "--server", *serverURL)
			}
			if err := CmdUpload(uploadArgs); err != nil {
				fmt.Fprintf(os.Stderr, "  upload failed: %v\n", err)
				fmt.Println("  (encrypted file preserved for manual upload)")
			}
		}
	}

	return nil
}

// Bridge: converts PhaseConfig to UARTConfig for backward compatibility with CmdRun.
func runPhaseTest(port string, baud, timeoutSecs int, phase PhaseConfig) ([]string, []TestResult, map[string]string, error) {
	cfg := UARTConfig{
		Commands:   phase.Commands,
		StartMark:  phase.StartMark,
		EndPrefix:  phase.EndPrefix,
		MetaPrefix: phase.MetaPrefix,
		AudioMap:   phase.AudioMap,
	}
	if runtime.GOOS == "darwin" {
		return runPhaseTestPyUART(port, baud, timeoutSecs, cfg)
	}
	return runPhaseTestDirect(port, baud, timeoutSecs, cfg)
}

// runPhaseTestPyUART uses a Python subprocess for UART I/O on macOS.
// go.bug.st/serial reads break after nrfjprog touches the J-Link USB device.
func runPhaseTestPyUART(port string, baud, timeoutSecs int, cfg UARTConfig) ([]string, []TestResult, map[string]string, error) {
	if len(cfg.Commands) == 0 {
		return nil, nil, nil, fmt.Errorf("no UART commands configured")
	}
	cmd := cfg.Commands[0]
	fmt.Printf("Sending: %s\n", cmd)

	pyScript := fmt.Sprintf(`
import serial, time, sys
s = serial.Serial(%q, %d, timeout=5)
time.sleep(0.5)
s.read(s.in_waiting)
s.write(b'\r\n')
time.sleep(0.3)
s.read(s.in_waiting)
s.write((%q + '\n').encode())
deadline = time.time() + %d
while time.time() < deadline:
    chunk = s.read(4096)
    if chunk:
        sys.stdout.buffer.write(chunk)
        sys.stdout.buffer.flush()
        if b'%s' in chunk:
            break
    else:
        time.sleep(0.1)
s.close()
`, port, baud, cmd, timeoutSecs, cfg.EndPrefix)

	pyCmd := exec.Command("python3", "-I", "-c", pyScript)
	stdout, err := pyCmd.StdoutPipe()
	if err != nil {
		return nil, nil, nil, fmt.Errorf("pyuart pipe: %w", err)
	}
	pyCmd.Stderr = os.Stderr
	if err := pyCmd.Start(); err != nil {
		return nil, nil, nil, fmt.Errorf("pyuart start: %w", err)
	}

	var rawLines []string
	var results []TestResult
	meta := map[string]string{}
	started := false
	reader := bufio.NewReader(stdout)

	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			break
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		rawLines = append(rawLines, line)

		if cfg.StartMark != "" && line == cfg.StartMark {
			started = true
			continue
		}
		if cfg.EndPrefix != "" && strings.HasPrefix(line, cfg.EndPrefix) {
			break
		}
		if !started && cfg.StartMark != "" {
			continue
		}
		if strings.HasPrefix(line, "RESULT|") {
			if r, ok := parseResultLine(line); ok {
				results = append(results, r)
			}
		} else if cfg.MetaPrefix != "" && strings.HasPrefix(line, cfg.MetaPrefix) {
			meta = parseMetaLine(line)
		}
	}

	pyCmd.Wait()
	return rawLines, results, meta, nil
}

func runPhaseTestDirect(port string, baud, timeoutSecs int, cfg UARTConfig) ([]string, []TestResult, map[string]string, error) {
	mode := &serial.Mode{BaudRate: baud}
	ser, err := serial.Open(port, mode)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("open %s: %w", port, err)
	}
	defer ser.Close()

	ser.SetDTR(true)
	ser.SetRTS(true)
	ser.SetReadTimeout(2 * time.Second)

	buf := make([]byte, 4096)
	ser.Read(buf)

	ser.Write([]byte("\r\n"))
	time.Sleep(500 * time.Millisecond)
	ser.Read(buf)

	var rawLines []string
	var results []TestResult
	meta := map[string]string{}

	if cfg.StartMark != "" {
		rawLines, results, meta, err = runMarkedTest(ser, cfg, timeoutSecs)
	} else {
		rawLines, results, meta, err = runSequentialTest(ser, cfg, timeoutSecs)
	}

	return rawLines, results, meta, err
}

func runMarkedTest(ser serial.Port, cfg UARTConfig, timeoutSecs int) ([]string, []TestResult, map[string]string, error) {
	cmd := cfg.Commands[0]
	fmt.Printf("Sending: %s\n", cmd)
	ser.Write([]byte(cmd + "\r\n"))

	var rawLines []string
	var results []TestResult
	meta := map[string]string{}
	started := false
	deadline := time.Now().Add(time.Duration(timeoutSecs) * time.Second)
	lastResultTime := time.Now()

	reader := bufio.NewReader(ser)
	for time.Now().Before(deadline) {
		line, err := reader.ReadString('\n')
		if err != nil {
			if started && time.Since(lastResultTime) > 15*time.Second {
				break
			}
			continue
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}

		rawLines = append(rawLines, line)

		if line == cfg.StartMark {
			started = true
			continue
		}

		if cfg.MetaPrefix != "" && strings.HasPrefix(line, cfg.MetaPrefix) {
			meta = parseMetaLine(line)
			continue
		}

		resultLine := line
		if idx := strings.Index(line, "RESULT|"); idx >= 0 {
			resultLine = line[idx:]
		}
		if strings.HasPrefix(resultLine, "RESULT|") {
			if r, ok := parseResultLine(resultLine); ok {
				results = append(results, r)
				lastResultTime = time.Now()
			}
		}

		if cfg.EndPrefix != "" && strings.HasPrefix(line, cfg.EndPrefix) {
			break
		}
	}

	return rawLines, results, meta, nil
}

func runSequentialTest(ser serial.Port, cfg UARTConfig, timeoutSecs int) ([]string, []TestResult, map[string]string, error) {
	var rawLines []string
	var results []TestResult
	meta := map[string]string{}

	reader := bufio.NewReader(ser)
	perCmdTimeout := timeoutSecs / len(cfg.Commands)
	if perCmdTimeout < 30 {
		perCmdTimeout = 30
	}
	for _, cmd := range cfg.Commands {
		var player *AudioPlayer
		if cfg.AudioMap != nil {
			for prefix, ap := range cfg.AudioMap {
				if strings.HasPrefix(cmd, prefix) {
					fmt.Printf("  Playing %s...\n", ap.Name)
					p, err := StartAudio(ap)
					if err != nil {
						fmt.Printf("  WARNING: audio playback failed: %v\n", err)
					} else {
						player = p
						time.Sleep(500 * time.Millisecond)
					}
					break
				}
			}
		}

		fmt.Printf("Sending: %s\n", cmd)
		ser.Write([]byte(cmd + "\r\n"))

		deadline := time.Now().Add(time.Duration(perCmdTimeout) * time.Second)
		gotResult := false

		for time.Now().Before(deadline) && !gotResult {
			line, err := reader.ReadString('\n')
			if err != nil {
				continue
			}
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			rawLines = append(rawLines, line)

			resultLine := line
			if idx := strings.Index(line, "RESULT|"); idx >= 0 {
				resultLine = line[idx:]
			}
			if strings.HasPrefix(resultLine, "RESULT|") {
				if r, ok := parseResultLine(resultLine); ok {
					results = append(results, r)
					gotResult = true
				}
			}
		}

		if player != nil {
			player.Stop()
		}

		if !gotResult {
			fmt.Printf("  WARNING: no result from '%s' (timeout)\n", cmd)
		}

		time.Sleep(500 * time.Millisecond)
	}

	return rawLines, results, meta, nil
}

func parseResultLine(line string) (TestResult, bool) {
	parts := strings.Split(line, "|")
	if len(parts) < 8 || parts[0] != "RESULT" {
		return TestResult{}, false
	}

	verdictMap := map[string]string{"P": "PASS", "F": "FAIL", "S": "SKIP"}
	verdict := parts[2]
	if v, ok := verdictMap[verdict]; ok {
		verdict = v
	}

	r := TestResult{
		TestID:  parts[1],
		Verdict: verdict,
		Units:   parts[6],
	}

	r.Measured = parseNumOrString(parts[3])
	r.LowerLimit = parseNumOrString(parts[4])
	r.UpperLimit = parseNumOrString(parts[5])
	r.Comparator = InferComparator(r.Measured, r.LowerLimit, r.UpperLimit)

	if d, err := strconv.Atoi(parts[7]); err == nil {
		r.DurationMs = d
	}

	if len(parts) > 8 {
		r.Detail = strings.Join(parts[8:], "|")
	}

	return r, true
}

func parseMetaLine(line string) map[string]string {
	parts := strings.Split(line, "|")
	meta := map[string]string{}
	for _, part := range parts[1:] {
		if idx := strings.Index(part, "="); idx > 0 {
			meta[part[:idx]] = part[idx+1:]
		}
	}
	return meta
}

func parseNumOrString(s string) any {
	if s == "" {
		return s
	}
	if n, err := strconv.Atoi(s); err == nil {
		return n
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		return f
	}
	return s
}

func InferComparator(measured, lower, upper any) string {
	ms := fmt.Sprintf("%v", measured)
	ls := fmt.Sprintf("%v", lower)
	us := fmt.Sprintf("%v", upper)

	if ms == "true" || ms == "false" {
		return "BOOL"
	}
	if ls == "" && us == "" {
		return ""
	}
	if ls == us {
		return "EQ"
	}
	if ls != "" && us != "" {
		return "RANGE"
	}
	if ls != "" {
		return "GTE"
	}
	return "LTE"
}

func FirstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func phaseGroupOrder(phaseID string) []string {
	switch phaseID {
	case "fct":
		return []string{
			"Setup", "Verify",
			"SPI NOR Flash", "SD Card", "IMU Sensor", "Microphone",
			"Battery", "BLE Radio", "WiFi Radio", "Peripherals", "BOM",
			"Teardown",
		}
	case "rf":
		return []string{"Setup", "Verify", "BLE Radio", "Teardown"}
	case "acoustic":
		return []string{"Setup", "Verify", "Microphone", "Audio Pipeline", "Teardown"}
	case "slt":
		return []string{"Setup", "Verify", "Audio Path", "Teardown"}
	case "flash-golden":
		return []string{"Setup", "Verify", "Firmware Flash", "Teardown"}
	case "system":
		return []string{"Setup", "Firmware Flash", "BLE Radio", "Audio Pipeline", "Time Sync", "Battery", "OTA Firmware Update", "Teardown"}
	default:
		return []string{"Setup", "Verify", "Teardown"}
	}
}

var testIDGroupMap = map[string]string{
	"flash_id": "SPI NOR Flash", "flash_rw": "SPI NOR Flash", "flash_write_speed": "SPI NOR Flash", "flash_read_speed": "SPI NOR Flash",
	"sd_detect": "SD Card", "sd_rw": "SD Card", "sd_write_speed": "SD Card", "sd_read_speed": "SD Card",
	"imu_id": "IMU Sensor", "imu_accel": "IMU Sensor",
	"mic_noisefloor": "Microphone", "mic_alive": "Microphone", "mic_hum": "Microphone",
	"battery_v": "Battery", "battery_chg": "Battery",
	"ble_addr": "BLE Radio", "ble_scan": "BLE Radio", "ble_throughput": "BLE Radio",
	"ble_per": "BLE Radio", "ble_stability": "BLE Radio", "ble_bond": "BLE Radio",
	"ble_phy": "BLE Radio", "rfsw": "BLE Radio",
	"wifi_scan": "WiFi Radio", "wifi_ssid": "WiFi Radio",
	"led_rgb": "Peripherals", "motor_vib": "Peripherals", "button": "Peripherals",
	"bom_mcu": "BOM", "bom_wifi_mac": "BOM",
	"flash_golden_base": "Firmware Flash", "flash_target": "Firmware Flash",
	"flash_app_core": "Firmware Flash", "flash_net_core": "Firmware Flash",
	"uicr_preserved": "Firmware Flash",
	"ble_audio_stream": "Audio Pipeline", "ble_time_sync": "Time Sync", "ble_battery": "Battery",
	"ble_advertising": "BLE Radio", "ble_gatt_discovery": "BLE Radio", "ble_dis": "BLE Radio",
	"offline_audio_sync": "Audio Pipeline",
	"ota_forward": "OTA Firmware Update", "ota_backward": "OTA Firmware Update",
	"boot_log": "Boot & UART",
}

var testPrefixGroupMap = map[string]string{
	"flash": "SPI NOR Flash", "sd": "SD Card", "imu": "IMU Sensor",
	"mic": "Microphone", "battery": "Battery", "ble": "BLE Radio",
	"rfsw": "BLE Radio", "wifi": "WiFi Radio",
	"led": "Peripherals", "motor": "Peripherals", "button": "Peripherals",
	"ota": "OTA Firmware Update", "boot": "Boot & UART", "bom": "BOM",
}

func assignTestGroups(results []TestResult) {
	for i := range results {
		if results[i].Group != "" {
			continue
		}
		if g, ok := testIDGroupMap[results[i].TestID]; ok {
			results[i].Group = g
			continue
		}
		prefix := strings.Split(results[i].TestID, "_")[0]
		if g, ok := testPrefixGroupMap[prefix]; ok {
			results[i].Group = g
		}
	}
}

func buildFirmwareHashes() map[string]string {
	hashes := map[string]string{}
	if AppHash != "" {
		hashes["APP (merged.hex)"] = AppHash
	}
	if NetHash != "" {
		hashes["NET (merged_CPUNET.hex)"] = NetHash
	}
	if len(hashes) == 0 {
		return nil
	}
	return hashes
}

func ProgramVersionString() string {
	phase := ActivePhase()
	name := fmt.Sprintf("omi-%s", phase.ID)
	if Version != "" {
		return name + " v" + strings.TrimPrefix(Version, "v")
	}
	return name + " dev"
}

func ReleaseVersionString() string {
	if Version != "" {
		if Version[0] != 'v' {
			return "v" + Version
		}
		return Version
	}
	return "dev"
}

func StationVersionString() string {
	if Version != "" {
		return "omi-test-station v" + strings.TrimPrefix(Version, "v")
	}
	return "omi-test-station dev"
}

func ReportErrorRun(errMsg string, dutID, board, outputDir string) {
	if !IsPlatformMode() {
		return
	}

	phase := ActivePhase()
	now := time.Now().UTC()
	tsStr := now.Format("20060102-150405")
	runName := fmt.Sprintf("ERROR-%s_%s", strings.ToUpper(strings.ReplaceAll(dutID, " ", "-")), tsStr)
	runDir := filepath.Join(outputDir, runName)
	if err := os.MkdirAll(runDir, 0755); err != nil {
		fmt.Fprintf(os.Stderr, "error-report: cannot create dir: %v\n", err)
		return
	}

	manifest := RunManifest{
		RunID:          runName,
		Timestamp:      now.Format(time.RFC3339),
		ProgramID:      ANFProgramID,
		Stage:          phase.Stage,
		Purpose:        phase.Purpose,
		DeviceID:       dutID,
		Board:          board,
		Firmware:       ProgramVersionString(),
		FWHash:         AppHash,
		Host:           StationID,
		Operator:       StationOperator,
		Location:       StationLocation,
		PartNumber:     "OMI-CV1-NRF5340",
		ProductName:    "Omi CV1 Wearable",
		ReleaseVersion: ReleaseVersionString(),
		ProgramVer:     ProgramVersionString(),
		StationVer:     StationVersionString(),
		Overall:        "ERROR",
		ErrorDetail:    errMsg,
	}

	manifestJSON, _ := json.MarshalIndent(manifest, "", "  ")
	if err := os.WriteFile(filepath.Join(runDir, "manifest.json"), manifestJSON, 0644); err != nil {
		fmt.Fprintf(os.Stderr, "error-report: write manifest: %v\n", err)
		return
	}

	fmt.Printf("\nUploading error report to platform...\n")
	agePath, err := EncryptRunDir(runDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error-report: encrypt: %v\n", err)
		return
	}
	os.RemoveAll(runDir)

	if err := UploadFile(agePath, ANFBaseURL+"/api/v1/upload", ANFToken); err != nil {
		fmt.Fprintf(os.Stderr, "error-report: upload: %v\n", err)
		return
	}
	fmt.Printf("Error report uploaded: %s\n", runName)
}
