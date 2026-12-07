package station

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	anf "anandfactory/sdk"
	"go.bug.st/serial"
)

type TestResult struct {
	TestID      string       `json:"test_id"`
	Verdict     string       `json:"verdict"`
	Measured    any          `json:"measured"`
	LowerLimit  any          `json:"lower_limit"`
	UpperLimit  any          `json:"upper_limit"`
	Comparator  string       `json:"comparator"`
	Units       string       `json:"units"`
	StartMs     int64        `json:"start_ms"`
	EndMs       int64        `json:"end_ms"`
	DurationMs  int          `json:"duration_ms"`
	Detail      string       `json:"detail"`
	Phase       string       `json:"phase,omitempty"`
	Group       string       `json:"group,omitempty"`
	Attachments []Attachment `json:"attachments,omitempty"`
	Optional    bool         `json:"optional,omitempty"`
}

type Attachment struct {
	Type string `json:"type"`
	Name string `json:"name"`
	Data string `json:"data"`
}

type PhaseOrderEntry struct {
	Name   string   `json:"name"`
	Groups []string `json:"groups"`
}

type RunResults struct {
	Timestamp  string            `json:"timestamp"`
	Station    *StationMetadata  `json:"station,omitempty"`
	Results    []TestResult      `json:"results"`
	Summary    RunSummary        `json:"summary"`
	GroupOrder []string          `json:"group_order,omitempty"`
	PhaseOrder []PhaseOrderEntry `json:"phase_order,omitempty"`
}

type StationMetadata struct {
	ID          string           `json:"id"`
	Location    string           `json:"location"`
	Operator    string           `json:"operator"`
	Software    string           `json:"software"`
	Machine     MachineInfo      `json:"machine"`
	Instruments []InstrumentInfo `json:"instruments"`
}

type RunSummary struct {
	Pass    int    `json:"pass"`
	Fail    int    `json:"fail"`
	Skip    int    `json:"skip"`
	Total   int    `json:"total"`
	Verdict string `json:"verdict"`
}

func SendUARTCommand(port string, baud int, cmd string) error {
	mode := &serial.Mode{BaudRate: baud}
	ser, err := serial.Open(port, mode)
	if err != nil {
		return fmt.Errorf("open %s: %w", port, err)
	}
	defer ser.Close()

	ser.SetDTR(false)
	ser.SetRTS(false)
	ser.SetReadTimeout(2 * time.Second)

	time.Sleep(500 * time.Millisecond)
	buf := make([]byte, 4096)
	ser.Read(buf)

	ser.Write([]byte(cmd + "\r\n"))
	time.Sleep(2 * time.Second)
	ser.Read(buf)

	return nil
}

func RunPhaseTestDirect(port string, baud, timeoutSecs int, cfg UARTConfig, audio AudioOutput) ([]string, []TestResult, map[string]string, error) {
	mode := &serial.Mode{BaudRate: baud}
	ser, err := serial.Open(port, mode)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("open %s: %w", port, err)
	}
	defer ser.Close()

	ser.SetDTR(false)
	ser.SetRTS(false)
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
		rawLines, results, meta, err = runSequentialTest(ser, cfg, timeoutSecs, audio)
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

func runSequentialTest(ser serial.Port, cfg UARTConfig, timeoutSecs int, audio AudioOutput) ([]string, []TestResult, map[string]string, error) {
	var rawLines []string
	var results []TestResult
	meta := map[string]string{}

	reader := bufio.NewReader(ser)
	perCmdTimeout := timeoutSecs
	if len(cfg.Commands) > 0 {
		perCmdTimeout = timeoutSecs / len(cfg.Commands)
	}
	if perCmdTimeout < 30 {
		perCmdTimeout = 30
	}
	for _, cmd := range cfg.Commands {
		var player *AudioPlayer
		if cfg.AudioMap != nil {
			for prefix, ap := range cfg.AudioMap {
				if strings.HasPrefix(cmd, prefix) {
					fmt.Printf("  Playing %s...\n", ap.Name)
					p, err := StartAudioWithInstrument(ap, audio)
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

func ProgramVersionString() string {
	name := ANFProgramName
	if name == "" {
		prog := ActiveProgram()
		name = fmt.Sprintf("anf-%s", prog.ID)
	}
	ver := ANFProgramVersion
	if ver == "" {
		ver = Version
	}
	if ver != "" {
		return name + " v" + strings.TrimPrefix(ver, "v")
	}
	return name + " dev"
}

func ReleaseVersionString() string {
	ver := ANFProgramVersion
	if ver == "" {
		ver = Version
	}
	if ver != "" {
		if ver[0] != 'v' {
			return "v" + ver
		}
		return ver
	}
	return "dev"
}

func StationVersionString() string {
	if Version != "" {
		return "anf-station v" + strings.TrimPrefix(Version, "v")
	}
	return "anf-station dev"
}

func ReportErrorRun(errMsg string, dutID, board, outputDir string) {
	if !HasCredentials() || ANFStationUUID == "" {
		return
	}

	prog := ActiveProgram()
	now := time.Now().UTC()
	tsStr := now.Format("20060102-150405")
	runName := fmt.Sprintf("ERROR-%s_%s", strings.ToUpper(strings.ReplaceAll(dutID, " ", "-")), tsStr)
	runDir := filepath.Join(outputDir, runName)
	if err := os.MkdirAll(runDir, 0755); err != nil {
		fmt.Fprintf(os.Stderr, "error-report: cannot create dir: %v\n", err)
		return
	}

	logFile := ""
	logPath := ""
	logData := GetCapturedLog()
	if len(logData) > 0 {
		logName := "run_log.txt"
		if prog.Stage != "" {
			logName = prog.Stage + "_log.txt"
		}
		logFile = logName
		logPath = filepath.Join(runDir, logName)
		os.WriteFile(logPath, logData, 0644)
	}

	manifest := RunManifest{
		RunID:       runName,
		Timestamp:   now.Format(time.RFC3339),
		ProgramID:   ANFProgramID,
		Stage:       prog.Stage,
		Purpose:     prog.Purpose,
		DeviceID:    dutID,
		Board:       board,
		Firmware:    ProgramVersionString(),
		FWHash:      AppHash,
		Host:        StationID,
		Operator:    StationOperator,
		Location:    StationLocation,
		Overall:     "ERROR",
		ErrorDetail: errMsg,
		LogFile:     logFile,
	}

	manifestJSON, _ := json.MarshalIndent(manifest, "", "  ")
	if err := os.WriteFile(filepath.Join(runDir, "manifest.json"), manifestJSON, 0644); err != nil {
		fmt.Fprintf(os.Stderr, "error-report: write manifest: %v\n", err)
		return
	}

	fmt.Printf("\nUploading error report to platform...\n")
	if Platform() != nil && ANFPublicKey != "" {
		result, err := Platform().EncryptAndUpload(context.Background(), runDir, ANFPublicKey)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error-report: encrypt+upload failed: %v\n", err)
		} else {
			fmt.Printf("Error report uploaded: %s\n", result.RunID)
			return
		}
	} else if Platform() != nil && ANFStationUUID != "" {
		opts := &anf.UploadRunOptions{LogPath: logPath}
		run, err := Platform().UploadRun(context.Background(), ANFStationUUID, filepath.Join(runDir, "manifest.json"), opts)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error-report: upload failed: %v\n", err)
		} else {
			fmt.Printf("Error report uploaded: %s (log: %v)\n", run.RunID, run.HasLog)
			return
		}
	}
	fmt.Println("  (run dir preserved for manual upload)")
}
