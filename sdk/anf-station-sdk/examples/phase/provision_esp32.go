// Example ESP32 provision phase — no firmware flash, reads identity from eFuse.
//
// Use this pattern when your phase doesn't flash firmware:
// - Provision-only (read MAC, register device)
// - UART streaming tests (open serial, send commands, parse responses)
// - Post-flash validation (device already has production firmware)
package provision

import (
	"fmt"

	"anf-station-sdk/station"
)

type Phase struct {
	station.PhaseCtx
}

func New() *Phase { return &Phase{} }

func (p *Phase) Info() station.PhaseInfo {
	return station.PhaseInfo{
		ID:       "provision",
		Name:     "Provision",
		FullName: "Device Provisioning",
		Stage:    "provision",
		Purpose:  "Read device identity and register on platform",
		Capabilities: station.Capabilities{
			Programmer:    station.Required,
			DUTIdentifier: station.Required,
			// No UART, no BLE — just probe access
		},
		// No FirmwareImages — this phase doesn't flash
	}
}

func (p *Phase) Run(ctx *station.RunContext) error {
	p.PhaseCtx.Init(ctx)
	p.PhaseName = "Provision"

	preflight, err := ctx.Preflight()
	p.Results = append(p.Results, preflight)
	if err != nil {
		return err
	}

	if err := ctx.CreateRunDir("provision"); err != nil {
		return fmt.Errorf("create run dir: %w", err)
	}

	p.Results = append(p.Results, station.SetupResult(
		"register", "PASS",
		fmt.Sprintf("registered %s", ctx.Identity.Serial), 0,
	))

	return nil
}

func (p *Phase) Doctor() {
	fmt.Println("Checking provision prerequisites...")
}
