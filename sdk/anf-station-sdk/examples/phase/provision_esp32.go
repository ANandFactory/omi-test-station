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

type Phase struct{}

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

func (p *Phase) Run(ctx *station.RunContext) (*station.NodeCtx, error) {
	nc := station.NewNodeCtx(ctx)
	nc.PhaseName = "Provision"

	// 1. Read device identity (eFuse MAC for ESP32, FICR UID for nRF)
	preflight, err := ctx.Preflight()
	nc.Results = append(nc.Results, preflight)
	if err != nil {
		return nc, err
	}

	if err := ctx.CreateRunDir("provision"); err != nil {
		return nc, fmt.Errorf("create run dir: %w", err)
	}

	// 2. Device-specific provisioning logic
	// Example: register device on platform, write serial to OTP/UICR
	nc.Results = append(nc.Results, station.SetupResult(
		"register", "PASS",
		fmt.Sprintf("registered %s", ctx.Identity.Serial), 0,
	))

	return nc, nil
}

func (p *Phase) Doctor() {
	fmt.Println("Checking provision prerequisites...")
}
