package acoustic

import (
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"omi-test-station/station"
)

//go:embed embed/merged.hex
var appHex []byte

//go:embed embed/merged_CPUNET.hex
var netHex []byte

//go:embed embed/tone_1khz_5s.wav
var toneWAV []byte

type acousticPhase struct{}

func New() station.Phase { return &acousticPhase{} }

func (p *acousticPhase) Info() station.PhaseInfo {
	return station.PhaseInfo{
		ID:         "acoustic",
		Name:       "Acoustic",
		FullName:   "Acoustic Quality Validation",
		Stage:      "acoustic",
		Purpose:    "Acoustic — Microphone Quality Validation",
		BinaryName: "omi-acoustic",
		AppHex:     appHex,
		NetHex:     netHex,
	}
}

func (p *acousticPhase) Run(ctx *station.RunContext) (*station.PhaseResult, error) {
	info := p.Info()
	result := &station.PhaseResult{
		Meta:       map[string]string{},
		GroupOrder: []string{"Setup", "Verify", "Microphone", "Audio Pipeline", "Teardown"},
	}

	ctx.DetectJLinkIfNeeded()

	preflight, err := ctx.Preflight()
	result.Results = append(result.Results, preflight)
	if err != nil {
		return result, err
	}

	flash, err := ctx.Flash(info.AppHex, info.NetHex)
	result.Results = append(result.Results, flash)
	if err != nil {
		return result, err
	}

	uartSetup, err := ctx.ResolveUART()
	if uartSetup.TestID != "" {
		result.Results = append(result.Results, uartSetup)
	}
	if err != nil {
		return result, err
	}

	if err := ctx.CreateRunDir(info.ID); err != nil {
		return result, fmt.Errorf("create run dir: %w", err)
	}
	ctx.PrintHeader(info.Name, info.FullName)

	cfg := station.UARTConfig{
		Commands: []string{"acoustic noisefloor", "acoustic rms", "acoustic tone 1000"},
		AudioMap: map[string]station.AudioPlayback{
			"acoustic tone": {WAV: toneWAV, Name: "tone_1khz_5s.wav"},
		},
	}
	rawLines, uartResults, meta, err := ctx.RunUARTTest(cfg)
	if err != nil {
		return result, fmt.Errorf("acoustic execution: %w", err)
	}
	if len(uartResults) == 0 {
		return result, fmt.Errorf("no test results received — check UART connection and firmware")
	}

	result.RawLines = rawLines
	result.Meta = meta
	result.Results = append(result.Results, uartResults...)

	os.WriteFile(filepath.Join(ctx.RunDir, "acoustic_raw.txt"), []byte(strings.Join(rawLines, "\n")), 0644)

	return result, nil
}

func (p *acousticPhase) Doctor() {
	station.CmdDoctor()
}

// Phase returns the legacy PhaseDefinition for backward compatibility.
func Phase() station.PhaseDefinition {
	return station.PhaseDefinition{
		Config: station.PhaseConfig{
			ID:         "acoustic",
			Name:       "Acoustic",
			FullName:   "Acoustic Quality Validation",
			Stage:      "acoustic",
			Commands:   []string{"acoustic noisefloor", "acoustic rms", "acoustic tone 1000"},
			Purpose:    "Acoustic — Microphone Quality Validation",
			BinaryName: "omi-acoustic",
			AudioMap: map[string]station.AudioPlayback{
				"acoustic tone": {WAV: toneWAV, Name: "tone_1khz_5s.wav"},
			},
		},
		AppHex: appHex,
		NetHex: netHex,
	}
}
