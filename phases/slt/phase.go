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
		Capabilities: station.Capabilities{
			Programmer:    station.Required,
			DUTIdentifier: station.Required,
			UART:          station.Required,
			BLE:           station.Required,
			AudioOutput:   station.Required,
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
	ctx      *station.RunContext
	info     station.PhaseInfo
	rawLines []string
}

func (p *sltPhase) Run(ctx *station.RunContext) (*station.PhaseResult, error) {
	info := p.Info()
	st := &sltState{ctx: ctx, info: info}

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
		GroupOrder: []string{"SLT > Setup", "SLT > Verify", "SLT > Audio Path", "SLT > Teardown"},
	}, runErr
}

func (st *sltState) buildTree() *station.TestNode {
	return &station.TestNode{
		ID:   "slt",
		Name: "SLT",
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
				Name: "UART SLT Test",
				Run: func(nc *station.NodeCtx) {
					cfg := station.UARTConfig{
						Commands: []string{"slt mic_to_sd 5", "slt mic_to_ble 5", "slt sd_to_ble"},
						AudioMap: map[string]station.AudioPlayback{
							"slt mic_to_sd":  {WAV: speechWAV, Name: "conv_speech_5s.wav"},
							"slt mic_to_ble": {WAV: speechWAV, Name: "conv_speech_5s.wav"},
						},
					}
					rawLines, uartResults, meta, err := st.ctx.RunUARTTest(cfg)
					if err != nil {
						nc.AddResult(station.TestResult{
							TestID: "uart_test", Verdict: "FAIL",
							Detail: fmt.Sprintf("SLT execution: %v", err),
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
						os.WriteFile(filepath.Join(st.ctx.RunDir, "slt_raw.txt"), []byte(strings.Join(rawLines, "\n")), 0644)
					}
				},
			},
		},
	}
}

func (p *sltPhase) Doctor() {
}
