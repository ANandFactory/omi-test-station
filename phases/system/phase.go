package system

import (
	"embed"
	"fmt"
	"os/exec"
	"strings"

	"omi-test-station/station"
)

//go:embed embed/firmware
var firmwareFS embed.FS

type systemPhase struct{}

func New() station.Phase { return &systemPhase{} }

func (p *systemPhase) Info() station.PhaseInfo {
	return station.PhaseInfo{
		ID:         "system",
		Name:       "System",
		FullName:   "Production System Test",
		Stage:      "system",
		Purpose:    "System — BLE Feature Tests + OTA Validation",
		BinaryName: "omi-system",
		Capabilities: station.Capabilities{
			Programmer:    station.Required,
			DUTIdentifier: station.Required,
			BLE:           station.Required,
			AudioOutput:   station.Required,
			Camera:        station.Optional,
		},
		CausesAPROTECT: true,
	}
}

func (p *systemPhase) Run(ctx *station.RunContext) (*station.PhaseResult, error) {
	info := p.Info()
	result := &station.PhaseResult{
		Meta:       map[string]string{},
		GroupOrder: []string{"Setup", "Firmware Flash", "Boot", "BLE Connectivity", "LED Visual", "Audio Path — Online", "Audio Path — Offline", "System Services"},
	}

	ctx.DetectJLinkIfNeeded()

	preflight, err := ctx.Preflight()
	result.Results = append(result.Results, preflight)
	if err != nil {
		return result, err
	}

	if err := ctx.CreateRunDir(info.ID); err != nil {
		return result, fmt.Errorf("create run dir: %w", err)
	}
	ctx.PrintHeader(info.Name, info.FullName)

	testResults, meta, err := station.RunSystemTest(ctx, firmwareFS, "embed/firmware")
	result.Meta = meta
	result.Results = append(result.Results, testResults...)
	if err != nil {
		return result, err
	}

	return result, nil
}

func (p *systemPhase) Doctor() {
	checkDeps()
}

func checkDeps() {
	fmt.Println()
	fmt.Println("BLE bridge (macOS only):")
	py, err := exec.LookPath("python3")
	if err != nil {
		fmt.Println("  python3: NOT FOUND — required for BLE bridge on macOS")
		return
	}
	fmt.Printf("  python3: %s\n", py)

	cmd := exec.Command("python3", "-c", "import bleak; print(bleak.__version__)")
	out, err := cmd.Output()
	if err != nil {
		fmt.Printf("  bleak: NOT INSTALLED\n")
	} else {
		fmt.Printf("  bleak: %s\n", strings.TrimSpace(string(out)))
	}
}
