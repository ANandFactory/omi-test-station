package system

import (
	"embed"
	"fmt"
	"os/exec"
	"strings"

	"omi-test-station/station"
)

//go:embed embed/scripts
var scriptsFS embed.FS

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
	}
}

func (p *systemPhase) Run(ctx *station.RunContext) (*station.PhaseResult, error) {
	info := p.Info()
	result := &station.PhaseResult{
		Meta:       map[string]string{},
		GroupOrder: []string{"Setup", "Firmware Flash", "BLE Radio", "Audio Pipeline", "Time Sync", "Battery", "OTA Firmware Update", "Teardown"},
	}

	ctx.DetectJLinkIfNeeded()

	if err := ctx.CreateRunDir(info.ID); err != nil {
		return result, fmt.Errorf("create run dir: %w", err)
	}
	ctx.PrintHeader(info.Name, info.FullName)

	testResults, meta, err := station.RunSystemTest(ctx, scriptsFS, "embed/scripts", firmwareFS, "embed/firmware")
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

// Phase returns the legacy PhaseDefinition for backward compatibility.
func Phase() station.PhaseDefinition {
	return station.PhaseDefinition{
		Config: station.PhaseConfig{
			ID:         "system",
			Name:       "System",
			FullName:   "Production System Test",
			Stage:      "system",
			Purpose:    "System — BLE Feature Tests + OTA Validation",
			BinaryName: "omi-system",
			Hooks: station.PhaseHooks{
				CustomTest:    systemTest,
				SkipUART:      true,
				SkipFlash:     true,
				SkipPreflight: true,
				Doctor:        checkDeps,
			},
		},
	}
}

func systemTest(ctx *station.RunContext) ([]station.TestResult, map[string]string, error) {
	return station.RunSystemTest(ctx, scriptsFS, "embed/scripts", firmwareFS, "embed/firmware")
}

func checkDeps() {
	fmt.Println()
	fmt.Println("Python environment:")
	py, err := exec.LookPath("python3")
	if err != nil {
		fmt.Println("  python3: NOT FOUND — required for BLE host and OTA tests")
		return
	}
	fmt.Printf("  python3: %s\n", py)

	for _, pkg := range []string{"bleak", "serial", "opuslib"} {
		cmd := exec.Command("python3", "-c", fmt.Sprintf("import %s; print(%s.__version__)", pkg, pkg))
		out, err := cmd.Output()
		if err != nil {
			fmt.Printf("  %s: NOT INSTALLED\n", pkg)
		} else {
			fmt.Printf("  %s: %s\n", pkg, strings.TrimSpace(string(out)))
		}
	}
}
