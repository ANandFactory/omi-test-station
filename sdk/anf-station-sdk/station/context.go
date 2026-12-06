package station

import (
	"embed"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type RunContext struct {
	ProbeSerial    string
	UARTPort       string
	Baud           int
	Timeout        int
	DutID          string
	Board          string
	OutputDir      string
	NoFlash        bool
	NoUpload       bool
	NoEncrypt      bool
	PreserveState  bool
	ContinueOnFail bool
	FWVersion      string
	Pipeline       bool
	Verbose        bool
	ServerURL      string

	// Pipeline identity propagation (set by MFG phase after Provision step)
	PipelineChipUID  string
	PipelineSerial   string
	PipelineBoardRev string

	// Resolved identity (populated by Preflight)
	Identity *DeviceIdentity

	RunDir string
	RunID  string
	Meta   map[string]string

	FlashOpts FlashOpts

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
}

func (ctx *RunContext) Preflight() (TestResult, error) {
	t0 := time.Now()

	if ctx.Instruments.DUTIdentifier == nil {
		ms := int(time.Since(t0).Milliseconds())
		err := fmt.Errorf("no DUTIdentifier instrument -- cannot verify provisioning")
		r := SetupResult("preflight", "FAIL", err.Error(), ms)
		r.StartMs = t0.UnixMilli()
		r.EndMs = time.Now().UnixMilli()
		return r, err
	}

	identity, err := ResolveIdentity(ctx.Instruments.DUTIdentifier, ctx.PipelineChipUID, ctx.PipelineSerial)
	if err != nil {
		ms := int(time.Since(t0).Milliseconds())
		r := SetupResult("preflight", "FAIL", err.Error(), ms)
		r.StartMs = t0.UnixMilli()
		r.EndMs = time.Now().UnixMilli()
		return r, err
	}

	ctx.Identity = identity

	if ctx.Instruments.Programmer != nil {
		ctx.Instruments.Programmer.Reset()
	}
	ms := int(time.Since(t0).Milliseconds())
	r := SetupMeasured("preflight", "PASS",
		ms, 0, 10000, "ms",
		fmt.Sprintf("Device %s -- %s (via %s, probe: %s)", identity.ChipUID, identity.Serial, identity.Source, ctx.ProbeSerial),
		ms)
	r.StartMs = t0.UnixMilli()
	r.EndMs = time.Now().UnixMilli()
	return r, nil
}

func (ctx *RunContext) Flash(images map[string][]byte) (TestResult, error) {
	if ctx.Instruments.Programmer == nil {
		return SetupResult("flash", "FAIL", "no Programmer instrument", 0),
			fmt.Errorf("no Programmer instrument -- cannot flash")
	}
	fmt.Printf("Flashing firmware via %s...\n", ctx.Instruments.Programmer.Name())

	keys := make([]string, 0, len(images))
	for k := range images {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var paths []string
	for _, k := range keys {
		f, err := os.CreateTemp("", "fw-*.hex")
		if err != nil {
			return SetupResult("flash", "FAIL", err.Error(), 0), err
		}
		f.Write(images[k])
		f.Close()
		paths = append(paths, f.Name())
		defer os.Remove(f.Name())
	}

	t0 := time.Now()
	err := ctx.Instruments.Programmer.Flash(paths, ctx.FlashOpts)
	ms := int(time.Since(t0).Milliseconds())
	sec := float64(ms) / 1000.0

	if err != nil {
		return SetupMeasured("flash", "FAIL",
			0, 0.1, 120.0, "seconds",
			err.Error(), ms), fmt.Errorf("flash: %w", err)
	}

	totalKB := 0
	for _, data := range images {
		totalKB += len(data) / 1024
	}
	detail := fmt.Sprintf("%.1fs, %dKB via %s", sec, totalKB, ctx.Instruments.Programmer.Name())
	fmt.Println()

	return SetupMeasured("flash", "PASS",
		sec, 0.1, 120.0, "seconds",
		detail, ms), nil
}

func (ctx *RunContext) ResolveUART() (TestResult, error) {
	if ctx.UARTPort != "" {
		return TestResult{}, nil
	}

	t0 := time.Now()
	if ctx.Instruments.UART != nil {
		port := ctx.Instruments.UART.Port()
		if port != "" {
			ctx.UARTPort = port
			ms := int(time.Since(t0).Milliseconds())
			return SetupMeasured("uart", "PASS",
				ms, 0, 5000, "ms",
				fmt.Sprintf("%s @ %d baud via %s", ctx.UARTPort, ctx.Baud, ctx.Instruments.UART.Name()),
				ms), nil
		}
	}
	return TestResult{}, fmt.Errorf("no UART port configured and no UART instrument available")
}

func (ctx *RunContext) RunUARTTest(cfg UARTConfig) ([]string, []TestResult, map[string]string, error) {
	return RunPhaseTestDirect(ctx.UARTPort, ctx.Baud, ctx.Timeout, cfg, ctx.Instruments.Audio)
}

func (ctx *RunContext) ExtractScripts(fsys embed.FS, prefix string) (string, func(), error) {
	if prefix == "" {
		prefix = "embed/scripts"
	}
	tmpDir, err := os.MkdirTemp("", "anf-scripts-*")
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

func (ctx *RunContext) ReadSerial() string {
	return ctx.Instruments.DUTIdentifier.ReadSerial()
}

func (ctx *RunContext) ReadChipUID() string {
	return ctx.Instruments.DUTIdentifier.ReadChipUID()
}

func (ctx *RunContext) ReadHWIDs() HardwareIDs {
	id := ctx.Instruments.DUTIdentifier
	hw := id.ReadHardwareIDs()
	hw.ChipUID = id.ReadChipUID()
	hw.Serial = id.ReadSerial()
	hw.BoardRev = id.ReadBoardRev()
	return hw
}

func (ctx *RunContext) CreateRunDir(phaseID string) error {
	now := time.Now().UTC()
	tsStr := now.Format("20060102-150405")
	prefix := strings.ToUpper(phaseID) + "-"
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
