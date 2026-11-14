package station

import (
	"embed"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

type RunContext struct {
	JLink        string
	UARTPort     string
	Baud         int
	Timeout      int
	DutID        string
	Board        string
	OutputDir    string
	NoFlash      bool
	NoUpload     bool
	NoEncrypt    bool
	PreserveUICR bool
	FWVersion    string
	Pipeline     bool
	Verbose      bool
	ServerURL    string

	RunDir string
	RunID  string
	Meta   map[string]string

	// Legacy fields — used by CmdRun and old phase hooks during transition.
	Phase        PhaseConfig
	SetupResults []TestResult
	UARTResults  []TestResult
	HWIDs        HardwareIDs
	DeviceID     string
	SerialNumber string
	ScriptsDir   string
}

func (ctx *RunContext) DetectJLinkIfNeeded() {
	if ctx.JLink != "" {
		return
	}
	if detected, err := DetectJLink(); err == nil && detected != "" {
		ctx.JLink = detected
	}
}

func (ctx *RunContext) Preflight() (TestResult, error) {
	t0 := time.Now()
	if err := PreflightProvisioningFor(ctx.JLink); err != nil {
		return SetupResult("preflight", "FAIL",
			err.Error(), int(time.Since(t0).Milliseconds())), err
	}
	ms := int(time.Since(t0).Milliseconds())
	serial := ReadUICRSerial(ctx.JLink)
	return SetupMeasured("preflight", "PASS",
		ms, 0, 10000, "ms",
		fmt.Sprintf("Device provisioned — %s (J-Link: %s)", serial, ctx.JLink),
		ms), nil
}

func (ctx *RunContext) Flash(app, net []byte) (TestResult, error) {
	SetFirmware(app, net)

	fmt.Printf("Flashing firmware...\n")
	var flashArgs []string
	if ctx.JLink != "" {
		flashArgs = append(flashArgs, "--jlink", ctx.JLink)
	}
	if ctx.PreserveUICR {
		flashArgs = append(flashArgs, "--preserve-uicr", "--no-recover")
	}

	t0 := time.Now()
	err := CmdFlash(flashArgs)
	ms := int(time.Since(t0).Milliseconds())
	sec := float64(ms) / 1000.0

	if err != nil {
		return SetupMeasured("flash", "FAIL",
			0, 0.1, 120.0, "seconds",
			err.Error(), ms), fmt.Errorf("flash: %w", err)
	}

	fwSizeKB := len(app)/1024 + len(net)/1024
	detail := fmt.Sprintf("%.1fs, APP+NET %dKB", sec, fwSizeKB)
	fmt.Println()
	time.Sleep(1 * time.Second)

	return SetupMeasured("flash", "PASS",
		sec, 0.1, 120.0, "seconds",
		detail, ms), nil
}

func (ctx *RunContext) ResolveUART() (TestResult, error) {
	if ctx.UARTPort != "" {
		return TestResult{}, nil
	}

	t0 := time.Now()
	if ctx.JLink != "" {
		resolved, err := ResolveJLinkUART(ctx.JLink)
		if err != nil {
			return TestResult{}, fmt.Errorf("J-Link %s UART resolution failed: %w", ctx.JLink, err)
		}
		ctx.UARTPort = resolved
		fmt.Printf("J-Link %s → UART: %s\n", ctx.JLink, ctx.UARTPort)
	}
	if ctx.UARTPort == "" {
		detected, err := AutoDetectUART()
		if err != nil {
			return TestResult{}, fmt.Errorf("no UART specified and auto-detect failed: %w", err)
		}
		ctx.UARTPort = detected
		fmt.Printf("Auto-detected UART: %s\n", ctx.UARTPort)
	}

	ms := int(time.Since(t0).Milliseconds())
	return SetupMeasured("uart", "PASS",
		ms, 0, 5000, "ms",
		fmt.Sprintf("%s @ %d baud (detected in %dms)", ctx.UARTPort, ctx.Baud, ms),
		ms), nil
}

func (ctx *RunContext) RunUARTTest(cfg UARTConfig) ([]string, []TestResult, map[string]string, error) {
	if runtime.GOOS == "darwin" {
		return runPhaseTestPyUART(ctx.UARTPort, ctx.Baud, ctx.Timeout, cfg)
	}
	return runPhaseTestDirect(ctx.UARTPort, ctx.Baud, ctx.Timeout, cfg)
}

func (ctx *RunContext) ExtractScripts(fsys embed.FS, prefix string) (string, func(), error) {
	if prefix == "" {
		prefix = "embed/scripts"
	}
	tmpDir, err := os.MkdirTemp("", "omi-scripts-*")
	if err != nil {
		return "", nil, err
	}
	cleanup := func() { os.RemoveAll(tmpDir) }

	err = fs.WalkDir(fsys, prefix, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(prefix, path)
		dest := filepath.Join(tmpDir, rel)
		if d.IsDir() {
			return os.MkdirAll(dest, 0755)
		}
		if d.Name() == ".gitkeep" {
			return nil
		}
		data, err := fsys.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(dest, data, 0644)
	})
	if err != nil {
		cleanup()
		return "", nil, err
	}
	return tmpDir, cleanup, nil
}

func (ctx *RunContext) ReadUICRSerial() string {
	return ReadUICRSerial(ctx.JLink)
}

func (ctx *RunContext) ReadChipUID() string {
	return ReadChipUID(ctx.JLink)
}

func (ctx *RunContext) ReadHWIDs() HardwareIDs {
	hwIDs := HardwareIDs{}
	if ctx.JLink == "" {
		return hwIDs
	}
	hwIDs.ChipUID = ReadChipUID(ctx.JLink)
	hwIDs.Serial = ReadUICRSerial(ctx.JLink)
	ficr := ReadFICRInfo(ctx.JLink)
	hwIDs.FICRPart = ficr.FICRPart
	hwIDs.FICRVariant = ficr.FICRVariant
	hwIDs.FICRPackage = ficr.FICRPackage
	hwIDs.FlashKB = ficr.FlashKB
	hwIDs.RAMKB = ficr.RAMKB
	hwIDs.BTAddr = ficr.BTAddr
	return hwIDs
}

func (ctx *RunContext) CreateRunDir(phaseID string) error {
	now := time.Now().UTC()
	tsStr := now.Format("20060102-150405")
	prefix := strings.ToUpper(phaseID) + "-"
	if phaseID == "fct" {
		prefix = ""
	}
	ctx.RunID = fmt.Sprintf("%s%s_%s", prefix, strings.ToUpper(strings.ReplaceAll(ctx.DutID, " ", "-")), tsStr)
	ctx.RunDir = filepath.Join(ctx.OutputDir, ctx.RunID)
	return os.MkdirAll(ctx.RunDir, 0755)
}

func (ctx *RunContext) PrintHeader(phaseName, phaseFullName string) {
	fmt.Printf("=== %s Test Run ===\n", phaseName)
	fmt.Printf("  Station: %s (%s)\n", StationID, StationLocation)
	if ctx.UARTPort != "" {
		fmt.Printf("  UART:    %s @ %d\n", ctx.UARTPort, ctx.Baud)
	}
	fmt.Printf("  DUT ID:  %s\n", ctx.DutID)
	fmt.Printf("  Board:   %s\n", ctx.Board)
	fmt.Printf("  Phase:   %s\n", phaseFullName)
	fmt.Printf("  Run:     %s\n", ctx.RunID)
	fmt.Println()
}
