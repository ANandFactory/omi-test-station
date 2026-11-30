// Example phase implementation — copy to your product repo as phases/fct/phase.go
//
// This shows the standard pattern: embed firmware, declare capabilities,
// flash, run UART autotest, return results.
package fct

import (
	"fmt"

	"anf-station-sdk/station"
)

//go:embed embed/merged.hex
var appHex []byte

//go:embed embed/merged_CPUNET.hex
var netHex []byte

type Phase struct{}

func New() *Phase { return &Phase{} }

func (p *Phase) Info() station.PhaseInfo {
	return station.PhaseInfo{
		ID:       "fct",
		Name:     "FCT",
		FullName: "Functional Component Test",
		Stage:    "fct",
		Purpose:  "Validate all hardware components via on-chip self-test",
		Capabilities: station.Capabilities{
			Programmer:    station.Required,
			DUTIdentifier: station.Required,
			UART:          station.Required,
		},
		FirmwareImages: map[string][]byte{
			"app": appHex,
			"net": netHex, // omit if single-core
		},
	}
}

func (p *Phase) Run(ctx *station.RunContext) (*station.PhaseResult, error) {
	info := p.Info()
	result := &station.PhaseResult{
		Meta: map[string]string{},
	}

	// 1. Preflight — read device identity, verify it's provisioned
	preflight, err := ctx.Preflight()
	result.Results = append(result.Results, preflight)
	if err != nil {
		return result, err
	}

	// 2. Create run directory for artifacts
	if err := ctx.CreateRunDir(info.ID); err != nil {
		return result, fmt.Errorf("create run dir: %w", err)
	}
	ctx.PrintHeader(info.Name, info.FullName)

	// 3. Flash firmware
	flash, err := ctx.Flash(info.FirmwareImages)
	result.Results = append(result.Results, flash)
	if err != nil {
		return result, err
	}

	// 4. Run UART autotest — sends command, parses test results
	_, uartResults, meta, err := ctx.RunUARTTest(station.UARTConfig{
		Commands:   []string{"autotest"},
		StartMark:  "[AUTOTEST START]",
		EndPrefix:  "[AUTOTEST",
		MetaPrefix: "[META]",
	})
	result.Results = append(result.Results, uartResults...)
	result.Meta = meta

	return result, err
}

func (p *Phase) Doctor() {
	fmt.Println("Checking FCT prerequisites...")
	// Add product-specific checks here
}
