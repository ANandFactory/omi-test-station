package station

import (
	"embed"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"go.bug.st/serial"
)

type RunContext struct {
	ProbeSerial         string
	UARTPort       string
	Baud           int
	Timeout        int
	DutID          string
	Board          string
	OutputDir      string
	NoFlash        bool
	NoUpload       bool
	NoEncrypt      bool
	PreserveState   bool
	ContinueOnFail bool
	FWVersion      string
	Pipeline       bool
	Verbose        bool
	ServerURL      string

	// Pipeline identity propagation (set by orchestrator after Provision phase)
	PipelineChipUID  string
	PipelineSerial   string
	PipelineBoardRev string

	// Resolved identity (populated by Preflight)
	Identity *DeviceIdentity

	RunDir string
	RunID  string
	Meta   map[string]string

	Instruments       *InstrumentSet
	VisionCalibration *VisionCalibration

	// Test filtering (--only / --skip group names)
	OnlyGroups []string
	SkipGroups []string
}

func (ctx *RunContext) DetectProbeIfNeeded() {
	if ctx.ProbeSerial != "" {
		return
	}
	if ctx.Instruments.Programmer != nil {
		if s := ctx.Instruments.Programmer.ProbeSerial(); s != "" {
			ctx.ProbeSerial = s
			return
		}
	}
	if detected, err := DetectProbe(); err == nil && detected != "" {
		ctx.ProbeSerial = detected
	}
}

func (ctx *RunContext) Preflight() (TestResult, error) {
	t0 := time.Now()

	if ctx.Instruments.DUTIdentifier == nil {
		ms := int(time.Since(t0).Milliseconds())
		err := fmt.Errorf("no DUTIdentifier instrument — cannot verify provisioning")
		return SetupResult("preflight", "FAIL", err.Error(), ms), err
	}

	identity, err := ResolveIdentity(ctx.Instruments.DUTIdentifier, ctx.PipelineChipUID, ctx.PipelineSerial)
	if err != nil {
		ms := int(time.Since(t0).Milliseconds())
		return SetupResult("preflight", "FAIL", err.Error(), ms), err
	}

	ctx.Identity = identity

	if ctx.Instruments.Programmer != nil {
		ctx.Instruments.Programmer.Reset()
	}
	ms := int(time.Since(t0).Milliseconds())
	return SetupMeasured("preflight", "PASS",
		ms, 0, 10000, "ms",
		fmt.Sprintf("Device %s — %s (via %s, J-Link: %s)", identity.ChipUID, identity.Serial, identity.Source, ctx.ProbeSerial),
		ms), nil
}

func (ctx *RunContext) Flash(app, net []byte) (TestResult, error) {
	return ctx.flashWithInstruments(app, net)
}

func (ctx *RunContext) flashWithInstruments(app, net []byte) (TestResult, error) {
	if ctx.Instruments.Programmer == nil {
		return SetupResult("flash", "FAIL", "no Programmer instrument", 0),
			fmt.Errorf("no Programmer instrument — cannot flash")
	}
	fmt.Printf("Flashing firmware via %s...\n", ctx.Instruments.Programmer.Name())

	opts := FlashOpts{
		FullErase:      !ctx.PreserveState,
		PreserveState: ctx.PreserveState,
	}

	t0 := time.Now()
	err := FlashWithInstruments(ctx.Instruments.Programmer, app, net, opts)
	ms := int(time.Since(t0).Milliseconds())
	sec := float64(ms) / 1000.0

	if err != nil {
		return SetupMeasured("flash", "FAIL",
			0, 0.1, 120.0, "seconds",
			err.Error(), ms), fmt.Errorf("flash: %w", err)
	}

	fwSizeKB := len(app)/1024 + len(net)/1024
	detail := fmt.Sprintf("%.1fs, APP+NET %dKB via %s", sec, fwSizeKB, ctx.Instruments.Programmer.Name())
	fmt.Println()
	WaitAfterFlash()

	return SetupMeasured("flash", "PASS",
		sec, 0.1, 120.0, "seconds",
		detail, ms), nil
}

func (ctx *RunContext) ResolveUART() (TestResult, error) {
	if ctx.UARTPort != "" {
		return TestResult{}, nil
	}

	t0 := time.Now()

	port := ctx.Instruments.UART.Port()
	if port != "" {
		ctx.UARTPort = port
		ms := int(time.Since(t0).Milliseconds())
		fmt.Printf("Instrument %s → UART: %s\n", ctx.Instruments.UART.Name(), ctx.UARTPort)
		return SetupMeasured("uart", "PASS",
			ms, 0, 5000, "ms",
			fmt.Sprintf("%s @ %d baud via %s", ctx.UARTPort, ctx.Baud, ctx.Instruments.UART.Name()),
			ms), nil
	}

	if ctx.ProbeSerial != "" {
		resolved, err := ResolveProbeUART(ctx.ProbeSerial)
		if err != nil {
			return TestResult{}, fmt.Errorf("J-Link %s UART resolution failed: %w", ctx.ProbeSerial, err)
		}
		ctx.UARTPort = resolved
		fmt.Printf("J-Link %s → UART: %s\n", ctx.ProbeSerial, ctx.UARTPort)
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

func (ctx *RunContext) WaitForUARTShell(maxWait time.Duration) error {
	if ctx.UARTPort == "" {
		return fmt.Errorf("no UART port configured")
	}
	fmt.Printf("  Waiting for UART shell on %s...\n", ctx.UARTPort)
	t0 := time.Now()
	deadline := t0.Add(maxWait)
	attempt := 0

	for time.Now().Before(deadline) {
		attempt++
		func() {
			mode := &serial.Mode{BaudRate: ctx.Baud}
			ser, err := serial.Open(ctx.UARTPort, mode)
			if err != nil {
				return
			}
			defer ser.Close()

			ser.SetDTR(false)
			ser.SetRTS(false)
			ser.SetReadTimeout(1 * time.Second)

			time.Sleep(200 * time.Millisecond)
			buf := make([]byte, 4096)
			ser.Read(buf)

			ser.Write([]byte("\r\n"))
			time.Sleep(300 * time.Millisecond)
			n, _ := ser.Read(buf)
			if n > 0 {
				elapsed := time.Since(t0)
				fmt.Printf("  UART shell ready after %d attempts (%.1fs)\n", attempt, elapsed.Seconds())
				deadline = time.Time{}
			}
		}()
		if deadline.IsZero() {
			return nil
		}
		time.Sleep(500 * time.Millisecond)
	}

	elapsed := time.Since(t0)
	fmt.Printf("  UART shell not ready after %s\n", elapsed.Truncate(time.Millisecond))
	return fmt.Errorf("UART shell not ready after %s", maxWait)
}

func (ctx *RunContext) ReprobeUART() error {
	old := ctx.UARTPort
	ctx.UARTPort = ""
	_, err := ctx.ResolveUART()
	if err != nil {
		ctx.UARTPort = old
		return fmt.Errorf("UART re-probe failed: %w", err)
	}
	if ctx.UARTPort != old {
		fmt.Printf("  UART port changed: %s → %s\n", old, ctx.UARTPort)
	}
	return nil
}

func (ctx *RunContext) RunUARTTest(cfg UARTConfig) ([]string, []TestResult, map[string]string, error) {
	return runPhaseTestDirect(ctx.UARTPort, ctx.Baud, ctx.Timeout, cfg, ctx.Instruments.Audio)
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
	return ctx.Instruments.DUTIdentifier.ReadSerial()
}

func (ctx *RunContext) ReadChipUID() string {
	return ctx.Instruments.DUTIdentifier.ReadChipUID()
}

func (ctx *RunContext) ReadHWIDs() HardwareIDs {
	return ctx.readHWIDsFromInstruments()
}

func (ctx *RunContext) readHWIDsFromInstruments() HardwareIDs {
	id := ctx.Instruments.DUTIdentifier
	ficr := id.ReadFICR()
	ficr.ChipUID = id.ReadChipUID()
	ficr.Serial = id.ReadSerial()
	ficr.BoardRev = id.ReadBoardRev()
	return ficr
}

func (ctx *RunContext) CreateRunDir(phaseID string) error {
	now := time.Now().UTC()
	tsStr := now.Format("20060102-150405")
	prefix := strings.ToUpper(phaseID) + "-"
	if phaseID == "fct" {
		prefix = ""
	}
	dutLabel := ctx.DutID
	if ctx.Identity != nil && ctx.Identity.Serial != "" {
		dutLabel = ctx.Identity.Serial
	}
	ctx.RunID = fmt.Sprintf("%s%s_%s", prefix, strings.ToUpper(strings.ReplaceAll(dutLabel, " ", "-")), tsStr)
	outDir := ctx.OutputDir
	if !filepath.IsAbs(outDir) {
		if abs, err := filepath.Abs(outDir); err == nil {
			outDir = abs
		}
	}
	ctx.RunDir = filepath.Join(outDir, ctx.RunID)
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
