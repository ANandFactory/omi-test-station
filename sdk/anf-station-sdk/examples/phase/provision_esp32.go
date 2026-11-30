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

func (p *Phase) Run(ctx *station.RunContext) (*station.PhaseResult, error) {
	result := &station.PhaseResult{
		Meta: map[string]string{},
	}

	// 1. Read device identity (eFuse MAC for ESP32, FICR UID for nRF)
	preflight, err := ctx.Preflight()
	result.Results = append(result.Results, preflight)
	if err != nil {
		return result, err
	}

	if err := ctx.CreateRunDir("provision"); err != nil {
		return result, fmt.Errorf("create run dir: %w", err)
	}

	// 2. Device-specific provisioning logic
	// Example: register device on platform, write serial to OTP/UICR
	result.Results = append(result.Results, station.SetupResult(
		"register", "PASS",
		fmt.Sprintf("registered %s", ctx.Identity.Serial), 0,
	))

	return result, nil
}

func (p *Phase) Doctor() {
	fmt.Println("Checking provision prerequisites...")
}
