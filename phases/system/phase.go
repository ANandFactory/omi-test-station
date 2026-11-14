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
