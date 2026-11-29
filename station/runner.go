package station

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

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

type FCTResults struct {
	Timestamp  string            `json:"timestamp"`
	Station    *StationMetadata  `json:"station,omitempty"`
	Results    []TestResult      `json:"results"`
	Summary    FCTSummary        `json:"summary"`
	GroupOrder []string          `json:"group_order,omitempty"`
	PhaseOrder []PhaseOrderEntry `json:"phase_order,omitempty"`
}

type StationMetadata struct {
	ID          string           `json:"id"`
	Location    string           `json:"location"`
	Operator    string           `json:"operator"`
	Software    string           `json:"software"`
	Instruments []InstrumentInfo `json:"instruments"`
}

type FCTSummary struct {
	Pass    int    `json:"pass"`
	Fail    int    `json:"fail"`
	Skip    int    `json:"skip"`
	Total   int    `json:"total"`
	Verdict string `json:"verdict"`
}

type HardwareIDs struct {
	ChipUID     string            `json:"chip_uid,omitempty"`
	Serial      string            `json:"serial,omitempty"`
	BoardRev    string            `json:"board_rev,omitempty"`
	ChipFamily  string            `json:"chip_family,omitempty"`
	ChipVariant string            `json:"chip_variant,omitempty"`
	ChipPackage string            `json:"chip_package,omitempty"`
	FlashKB     int               `json:"flash_kb,omitempty"`
	RAMKB       int               `json:"ram_kb,omitempty"`
	BTAddr      string            `json:"bt_addr,omitempty"`
	Extra       map[string]string `json:"extra,omitempty"`
}

type RunManifest struct {
	RunID          string            `json:"run_id"`
	Timestamp      string            `json:"timestamp"`
	ProgramID      string            `json:"program_id"`
	Stage          string            `json:"stage"`
	Purpose        string            `json:"purpose"`
	DeviceID       string            `json:"device_id"`
	SerialNumber   string            `json:"serial_number,omitempty"`
	BoardRevision  string            `json:"board_revision,omitempty"`
	HWIDs          HardwareIDs       `json:"hardware_ids,omitempty"`
	Board          string            `json:"board"`
	Firmware       string            `json:"firmware"`
	FWHash         string            `json:"fw_hash,omitempty"`
	Host           string            `json:"host"`
	Operator       string            `json:"operator"`
	Location       string            `json:"location"`
	Instruments    []InstrumentInfo  `json:"instruments,omitempty"`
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
	Subunits       []Subunit         `json:"subunits,omitempty"`
	Meta           map[string]string `json:"meta,omitempty"`
}

type Subunit struct {
	Type       string `json:"type"`
	PartNumber string `json:"part_number"`
	Serial     string `json:"serial,omitempty"`
	Revision   string `json:"revision,omitempty"`
}

type Gate struct {
	Verdict string `json:"verdict"`
}

// SendUARTCommand opens a serial port, sends a single command, waits for any response, and closes.
func SendUARTCommand(port string, baud int, cmd string) error {
	mode := &serial.Mode{BaudRate: baud}
	ser, err := serial.Open(port, mode)
	if err != nil {
		return fmt.Errorf("open %s: %w", port, err)
	}
	defer ser.Close()

	if runtime.GOOS == "darwin" {
		ser.SetDTR(false)
		ser.SetRTS(false)
	} else {
		ser.SetDTR(true)
		ser.SetRTS(true)
	}
	ser.SetReadTimeout(2 * time.Second)

	time.Sleep(500 * time.Millisecond)
	buf := make([]byte, 4096)
	ser.Read(buf)

	ser.Write([]byte(cmd + "\r\n"))
	time.Sleep(2 * time.Second)
	ser.Read(buf)

	return nil
}

func runPhaseTestDirect(port string, baud, timeoutSecs int, cfg UARTConfig, audio AudioOutput) ([]string, []TestResult, map[string]string, error) {
	mode := &serial.Mode{BaudRate: baud}
	ser, err := serial.Open(port, mode)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("open %s: %w", port, err)
	}
	defer ser.Close()

	// macOS J-Link VCOM: DTR/RTS must be false to avoid resetting nRF53
	if runtime.GOOS == "darwin" {
		ser.SetDTR(false)
		ser.SetRTS(false)
	} else {
		ser.SetDTR(true)
		ser.SetRTS(true)
	}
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

func BuildSubunits(hwIDs HardwareIDs) []Subunit {
	su := Subunit{
		Type:       "nRF5340",
		PartNumber: "OMI-CV1-NRF5340",
		Serial:     hwIDs.Serial,
		Revision:   hwIDs.BoardRev,
	}
	return []Subunit{su}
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
	name := ANFProgramName
	if name == "" {
		phase := ActivePhase()
		name = fmt.Sprintf("omi-%s", phase.ID)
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

	if err := UploadFile(agePath, EffectiveBaseURL()+"/api/v1/upload", ANFToken); err != nil {
		fmt.Fprintf(os.Stderr, "error-report: upload: %v\n", err)
		return
	}
	fmt.Printf("Error report uploaded: %s\n", runName)
}
