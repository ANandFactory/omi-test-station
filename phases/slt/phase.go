package slt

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

//go:embed embed/conv_speech_5s.wav
var speechWAV []byte

type sltPhase struct{}

func New() station.Phase { return &sltPhase{} }

func (p *sltPhase) Info() station.PhaseInfo {
	return station.PhaseInfo{
		ID:         "slt",
		Name:       "SLT",
		FullName:   "System Level Test",
		Stage:      "slt",
		Purpose:    "SLT — Audio Path End-to-End (mic→SD, mic→BLE, SD→BLE)",
		BinaryName: "omi-slt",
		AppHex:     appHex,
		NetHex:     netHex,
	}
}

func (p *sltPhase) Run(ctx *station.RunContext) (*station.PhaseResult, error) {
	info := p.Info()
	result := &station.PhaseResult{
		Meta:       map[string]string{},
		GroupOrder: []string{"Setup", "Verify", "Audio Path", "Teardown"},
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
		Commands: []string{"slt mic_to_sd 5", "slt mic_to_ble 5", "slt sd_to_ble"},
		AudioMap: map[string]station.AudioPlayback{
			"slt mic_to_sd":  {WAV: speechWAV, Name: "conv_speech_5s.wav"},
			"slt mic_to_ble": {WAV: speechWAV, Name: "conv_speech_5s.wav"},
		},
	}
	rawLines, uartResults, meta, err := ctx.RunUARTTest(cfg)
	if err != nil {
		return result, fmt.Errorf("SLT execution: %w", err)
	}
	if len(uartResults) == 0 {
		return result, fmt.Errorf("no test results received — check UART connection and firmware")
	}

	result.RawLines = rawLines
	result.Meta = meta
	result.Results = append(result.Results, uartResults...)

	os.WriteFile(filepath.Join(ctx.RunDir, "slt_raw.txt"), []byte(strings.Join(rawLines, "\n")), 0644)

	return result, nil
}

func (p *sltPhase) Doctor() {
	station.CmdDoctor()
}

// Phase returns the legacy PhaseDefinition for backward compatibility.
func Phase() station.PhaseDefinition {
	return station.PhaseDefinition{
		Config: station.PhaseConfig{
			ID:         "slt",
			Name:       "SLT",
			FullName:   "System Level Test",
			Stage:      "slt",
			Commands:   []string{"slt mic_to_sd 5", "slt mic_to_ble 5", "slt sd_to_ble"},
			Purpose:    "SLT — Audio Path End-to-End (mic→SD, mic→BLE, SD→BLE)",
			BinaryName: "omi-slt",
			AudioMap: map[string]station.AudioPlayback{
				"slt mic_to_sd":  {WAV: speechWAV, Name: "conv_speech_5s.wav"},
				"slt mic_to_ble": {WAV: speechWAV, Name: "conv_speech_5s.wav"},
			},
		},
		AppHex: appHex,
		NetHex: netHex,
	}
}
