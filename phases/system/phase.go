package system

import (
	"embed"
	"fmt"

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
		GroupOrder: []string{"Setup", "Firmware Flash", "Boot", "BLE Connectivity", "System Services", "LED Visual", "Audio Path — Online", "Audio Path — Offline", "OTA Update", "Teardown"},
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

	if otaGroup := meta["ota_group"]; otaGroup != "" {
		for i, g := range result.GroupOrder {
			if g == "OTA Update" {
				result.GroupOrder[i] = otaGroup
				break
			}
		}
	}

	if err != nil {
		return result, err
	}

	return result, nil
}

func (p *systemPhase) Doctor() {
	checkDeps()
}

func checkDeps() {
	station.CheckSystemDeps()
}
