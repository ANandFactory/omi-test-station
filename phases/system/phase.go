package system

import (
	"embed"
	"fmt"
	"io/fs"
	"path/filepath"

	"omi-test-station/station"
)

//go:embed embed/firmware
var firmwareFS embed.FS

type systemPhase struct{}

func New() station.Phase { return &systemPhase{} }

func (p *systemPhase) Info() station.PhaseInfo {
	files := map[string][]byte{}
	fs.WalkDir(firmwareFS, "embed/firmware", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		data, readErr := firmwareFS.ReadFile(path)
		if readErr != nil {
			return nil
		}
		rel, _ := filepath.Rel("embed", path)
		files[rel] = data
		return nil
	})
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
		CausesDebugLock: true,
		EmbeddedFiles:   files,
	}
}

func (p *systemPhase) Run(ctx *station.RunContext) (*station.PhaseResult, error) {
	info := p.Info()
	pn := info.Name
	result := &station.PhaseResult{
		Meta:       map[string]string{},
		GroupOrder: []string{pn + " > Setup", pn + " > Firmware Flash", pn + " > Boot", pn + " > BLE Connectivity", pn + " > LED Visual", pn + " > Audio Path — Online", pn + " > Audio Path — Offline", pn + " > System Services", pn + " > OTA Update", pn + " > Teardown"},
	}

	ctx.DetectProbeIfNeeded()

	preflight, err := ctx.Preflight()
	station.PrefixGroup(&preflight, pn)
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
	for i := range testResults {
		station.PrefixGroup(&testResults[i], pn)
	}
	result.Results = append(result.Results, testResults...)

	if otaGroup := meta["ota_group"]; otaGroup != "" {
		for i, g := range result.GroupOrder {
			if g == pn+" > OTA Update" {
				result.GroupOrder[i] = pn + " > " + otaGroup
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
