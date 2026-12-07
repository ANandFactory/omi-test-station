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

type Phase struct {
	station.PhaseCtx
}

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

func (p *Phase) Run(ctx *station.RunContext) error {
	info := p.Info()
	p.PhaseCtx.Init(ctx)
	p.PhaseName = info.Name

	preflight, err := ctx.Preflight()
	p.Results = append(p.Results, preflight)
	if err != nil {
		return err
	}

	if err := ctx.CreateRunDir(info.ID); err != nil {
		return fmt.Errorf("create run dir: %w", err)
	}
	ctx.PrintHeader(info.Name, info.FullName)

	flash, err := ctx.Flash(info.FirmwareImages)
	p.Results = append(p.Results, flash)
	if err != nil {
		return err
	}

	_, uartResults, meta, err := ctx.RunUARTTest(station.UARTConfig{
		Commands:   []string{"autotest"},
		StartMark:  "[AUTOTEST START]",
		EndPrefix:  "[AUTOTEST",
		MetaPrefix: "[META]",
	})
	p.Results = append(p.Results, uartResults...)
	for k, v := range meta {
		p.Meta[k] = v
	}

	return err
}

func (p *Phase) Doctor() {
	fmt.Println("Checking test prerequisites...")
	// Add product-specific checks here
}
