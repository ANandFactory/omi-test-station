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
		Capabilities: station.Capabilities{
			Programmer:    station.Required,
			DUTIdentifier: station.Required,
			UART:          station.Required,
			AudioOutput:   station.Required,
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
	ctx      *station.RunContext
	info     station.PhaseInfo
	rawLines []string
}

func (p *acousticPhase) Run(ctx *station.RunContext) (*station.PhaseResult, error) {
	info := p.Info()
	st := &acousticState{ctx: ctx, info: info}

	tree := st.buildTree()
	nc := station.NewNodeCtx(ctx)
	nc.PhaseName = info.Name
	nr := station.Walk(tree, nc)

	var runErr error
	if nr.Verdict == "FAIL" {
		for _, r := range nc.Results {
			if r.Verdict == "FAIL" {
				runErr = fmt.Errorf("%s: %s", r.TestID, r.Detail)
				break
			}
		}
	}

	return &station.PhaseResult{
		Results:    nc.Results,
		RawLines:   st.rawLines,
		Meta:       nc.Meta,
		GroupOrder: []string{"Acoustic > Setup", "Acoustic > Verify", "Acoustic > Microphone", "Acoustic > Audio Pipeline", "Acoustic > Teardown"},
	}, runErr
}

func (st *acousticState) buildTree() *station.TestNode {
	return &station.TestNode{
		ID:   "acoustic",
		Name: "Acoustic",
		Setup: func(nc *station.NodeCtx) error {
			st.ctx.DetectProbeIfNeeded()
			return nil
		},
		Children: []*station.TestNode{
			{
				ID:   "preflight",
				Name: "Preflight",
				Run: func(nc *station.NodeCtx) {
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
				Run: func(nc *station.NodeCtx) {
					r, err := st.ctx.Flash(st.info.FirmwareImages)
					nc.AddResult(r)
					if err != nil {
						return
					}
				},
			},
			{
				ID:   "uart_resolve",
				Name: "UART Resolve",
				Run: func(nc *station.NodeCtx) {
					r, err := st.ctx.ResolveUART()
					if r.TestID != "" {
						nc.AddResult(r)
					}
					if err != nil {
						nc.AddResult(station.SetupResult("uart", "FAIL", err.Error(), 0))
						return
					}
				},
			},
			{
				ID:   "run_dir",
				Name: "Create Run Directory",
				Run: func(nc *station.NodeCtx) {
					if err := st.ctx.CreateRunDir(st.info.ID); err != nil {
						nc.AddResult(station.SetupResult("run_dir", "FAIL", err.Error(), 0))
						return
					}
					nc.RunDir = st.ctx.RunDir
					st.ctx.PrintHeader(st.info.Name, st.info.FullName)
				},
			},
			{
				ID:   "uart_test",
				Name: "UART Acoustic Test",
				Run: func(nc *station.NodeCtx) {
					cfg := station.UARTConfig{
						Commands: []string{"acoustic noisefloor", "acoustic rms", "acoustic tone 1000"},
						AudioMap: map[string]station.AudioPlayback{
							"acoustic tone": {WAV: toneWAV, Name: "tone_1khz_5s.wav"},
						},
					}
					rawLines, uartResults, meta, err := st.ctx.RunUARTTest(cfg)
					if err != nil {
						nc.AddResult(station.TestResult{
							TestID: "uart_test", Verdict: "FAIL",
							Detail: fmt.Sprintf("acoustic execution: %v", err),
						})
						return
					}
					if len(uartResults) == 0 {
						nc.AddResult(station.TestResult{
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
