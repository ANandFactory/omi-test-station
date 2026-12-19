package slt

import (
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	sdk "anf-station-sdk/station"
)

//go:embed embed/merged.hex
var appHex []byte

//go:embed embed/merged_CPUNET.hex
var netHex []byte

//go:embed embed/conv_speech_5s.wav
var speechWAV []byte

type sltPhase struct {
	sdk.PhaseCtx
}

func New() sdk.Phase { return &sltPhase{} }

func (p *sltPhase) Info() sdk.PhaseInfo {
	return sdk.PhaseInfo{
		ID:         "slt",
		Name:       "SLT",
		FullName:   "System Level Test",
		Stage:      "slt",
		Purpose:    "SLT — Audio Path End-to-End (mic→SD, mic→BLE, SD→BLE)",
		BinaryName: "omi-slt",
		Capabilities: sdk.Capabilities{
			Programmer:    sdk.Required,
			DUTIdentifier: sdk.Required,
			UART:          sdk.Required,
			BLE:           sdk.Required,
			AudioOutput:   sdk.Required,
		},
		FirmwareImages: map[string][]byte{
			"app": appHex,
			"net": netHex,
		},
		EmbeddedFiles: map[string][]byte{
			"firmware/merged.hex":        appHex,
			"firmware/merged_CPUNET.hex": netHex,
			"audio/conv_speech_5s.wav":   speechWAV,
		},
	}
}

type sltState struct {
	ctx      *sdk.RunContext
	info     sdk.PhaseInfo
	rawLines []string
}

func (p *sltPhase) Run(ctx *sdk.RunContext) error {
	info := p.Info()
	p.PhaseCtx.Init(ctx)
	p.PhaseName = info.Name

	st := &sltState{ctx: ctx, info: info}
	tree := st.buildTree()
	nr := sdk.Walk(tree, &p.PhaseCtx)

	if nr.Verdict == "FAIL" {
		for _, r := range p.Results {
			if r.Verdict == "FAIL" {
				return fmt.Errorf("%s: %s", r.TestID, r.Detail)
			}
		}
	}
	return nil
}

func (st *sltState) buildTree() *sdk.TestNode {
	return &sdk.TestNode{
		ID:   "slt",
		Name: "SLT",
		Setup: func(nc *sdk.PhaseCtx) error {
			st.ctx.DetectProbeIfNeeded()
			return nil
		},
		Children: []*sdk.TestNode{
			{
				ID:   "preflight",
				Name: "Preflight",
				Run: func(nc *sdk.PhaseCtx) {
					r, err := st.ctx.Preflight()
					nc.AddResult(r)
					if err != nil {
						return
					}
				},
			},
			{
				ID:   "flash",
				Name: "Flash",
				Run: func(nc *sdk.PhaseCtx) {
					results, err := st.ctx.Flash(st.info.FirmwareImages)
					for _, r := range results {
						nc.AddResult(r)
					}
					if err != nil {
						return
					}
				},
			},
			{
				ID:   "uart_resolve",
				Name: "UART Resolve",
				Run: func(nc *sdk.PhaseCtx) {
					r, err := st.ctx.ResolveUART()
					if r.TestID != "" {
						nc.AddResult(r)
					}
					if err != nil {
						nc.AddResult(sdk.SetupResult("uart", "FAIL", err.Error(), 0))
						return
					}
				},
			},
			{
				ID:   "run_dir",
				Name: "Create Run Directory",
				Run: func(nc *sdk.PhaseCtx) {
					if err := st.ctx.CreateRunDir(st.info.ID); err != nil {
						nc.AddResult(sdk.SetupResult("run_dir", "FAIL", err.Error(), 0))
						return
					}
					nc.RunDir = st.ctx.RunDir
					st.ctx.PrintHeader(st.info.Name, st.info.FullName)
				},
			},
			{
				ID:   "uart_test",
				Name: "UART SLT Test",
				Run: func(nc *sdk.PhaseCtx) {
					cfg := sdk.UARTConfig{
						Commands: []string{"slt mic_to_sd 5", "slt mic_to_ble 5", "slt sd_to_ble"},
						AudioMap: map[string]sdk.AudioPlayback{
							"slt mic_to_sd":  {WAV: speechWAV, Name: "conv_speech_5s.wav"},
							"slt mic_to_ble": {WAV: speechWAV, Name: "conv_speech_5s.wav"},
						},
					}
					rawLines, uartResults, meta, err := st.ctx.RunUARTTest(cfg)
					if err != nil {
						nc.AddResult(sdk.TestResult{
							TestID: "uart_test", Verdict: "FAIL",
							Detail: fmt.Sprintf("SLT execution: %v", err),
						})
						return
					}
					if len(uartResults) == 0 {
						nc.AddResult(sdk.TestResult{
							TestID: "uart_test", Verdict: "FAIL",
							Detail: "no test results received — check UART connection and firmware",
						})
						return
					}

					st.rawLines = rawLines
					for k, v := range meta {
						nc.Meta[k] = v
					}
					for _, r := range uartResults {
						nc.AddResult(r)
					}

					if st.ctx.RunDir != "" {
						os.WriteFile(filepath.Join(st.ctx.RunDir, "slt_raw.txt"), []byte(strings.Join(rawLines, "\n")), 0644)
					}
				},
			},
		},
	}
}

func (p *sltPhase) Doctor() {
}
