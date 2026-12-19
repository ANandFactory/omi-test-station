package system

import (
	"embed"
	"fmt"
	"io/fs"
	"path/filepath"

	sdk "anf-station-sdk/station"
)

//go:embed embed/firmware
var firmwareFS embed.FS

type systemPhase struct {
	sdk.PhaseCtx
}

func New() sdk.Phase { return &systemPhase{} }

func (p *systemPhase) Info() sdk.PhaseInfo {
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
	return sdk.PhaseInfo{
		ID:         "system",
		Name:       "System",
		FullName:   "Production System Test",
		Stage:      "system",
		Purpose:    "System — BLE Feature Tests + OTA Validation",
		BinaryName: "omi-system",
		Capabilities: sdk.Capabilities{
			Programmer:    sdk.Required,
			DUTIdentifier: sdk.Required,
			BLE:           sdk.Required,
			AudioOutput:   sdk.Required,
			Camera:        sdk.Optional,
		},
		CausesDebugLock: true,
		EmbeddedFiles:   files,
	}
}

func (p *systemPhase) Run(ctx *sdk.RunContext) error {
	info := p.Info()
	p.PhaseCtx.Init(ctx)
	p.PhaseName = info.Name

	ctx.DetectProbeIfNeeded()

	preflight, err := ctx.Preflight()
	p.AddResult(preflight)
	if err != nil {
		return err
	}

	if err := ctx.CreateRunDir(info.ID); err != nil {
		return fmt.Errorf("create run dir: %w", err)
	}
	ctx.PrintHeader(info.Name, info.FullName)

	sysPC, err := RunSystemTest(ctx, firmwareFS, "embed/firmware")
	for k, v := range sysPC.Meta {
		p.Meta[k] = v
	}
	p.Results = append(p.Results, sysPC.Results...)
	p.ApplyPhaseName(info.Name)

	return err
}

func (p *systemPhase) Doctor() {
	CheckSystemDeps()
}
