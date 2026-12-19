package acoustic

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

//go:embed embed/tone_1khz_5s.wav
var toneWAV []byte

type acousticPhase struct {
	sdk.PhaseCtx
}

func New() sdk.Phase { return &acousticPhase{} }

func (p *acousticPhase) Info() sdk.PhaseInfo {
	return sdk.PhaseInfo{
		ID:         "acoustic",
		Name:       "Acoustic",
		FullName:   "Acoustic Quality Validation",
		Stage:      "acoustic",
		Purpose:    "Acoustic — Microphone Quality Validation",
		BinaryName: "omi-acoustic",
		Capabilities: sdk.Capabilities{
			Programmer:    sdk.Required,
			DUTIdentifier: sdk.Required,
			UART:          sdk.Required,
			AudioOutput:   sdk.Required,
		},
		FirmwareImages: map[string][]byte{
			"app": appHex,
			"net": netHex,
		},
		EmbeddedFiles: map[string][]byte{
			"firmware/merged.hex":        appHex,
			"firmware/merged_CPUNET.hex": netHex,
			"audio/tone_1khz_5s.wav":     toneWAV,
		},
	}
}

type acousticState struct {
	ctx      *sdk.RunContext
	info     sdk.PhaseInfo
	rawLines []string
}

func (p *acousticPhase) Run(ctx *sdk.RunContext) error {
	info := p.Info()
	p.PhaseCtx.Init(ctx)
	p.PhaseName = info.Name

	st := &acousticState{ctx: ctx, info: info}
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

func (st *acousticState) buildTree() *sdk.TestNode {
	return &sdk.TestNode{
		ID:   "acoustic",
		Name: "Acoustic",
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
				Name: "UART Acoustic Test",
				Run: func(nc *sdk.PhaseCtx) {
					cfg := sdk.UARTConfig{
						Commands: []string{"acoustic noisefloor", "acoustic rms", "acoustic tone 1000"},
						AudioMap: map[string]sdk.AudioPlayback{
							"acoustic tone": {WAV: toneWAV, Name: "tone_1khz_5s.wav"},
						},
					}
					rawLines, uartResults, meta, err := st.ctx.RunUARTTest(cfg)
					if err != nil {
						nc.AddResult(sdk.TestResult{
							TestID: "uart_test", Verdict: "FAIL",
							Detail: fmt.Sprintf("acoustic execution: %v", err),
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
						os.WriteFile(filepath.Join(st.ctx.RunDir, "acoustic_raw.txt"), []byte(strings.Join(rawLines, "\n")), 0644)
					}
				},
			},
		},
	}
}

func (p *acousticPhase) Doctor() {
}
