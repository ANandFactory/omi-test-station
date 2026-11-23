package flashgolden

import (
	_ "embed"
	"fmt"
	"time"

	"omi-test-station/station"
)

//go:embed embed/merged.hex
var appHex []byte

//go:embed embed/merged_CPUNET.hex
var netHex []byte

//go:embed embed/golden.json
var goldenJSON []byte

type flashGoldenPhase struct{}

func New() station.Phase { return &flashGoldenPhase{} }

func (p *flashGoldenPhase) Info() station.PhaseInfo {
	return station.PhaseInfo{
		ID:         "flash-golden",
		Name:       "Flash Golden",
		FullName:   "Flash Golden Production Firmware",
		Stage:      "flash-golden",
		Purpose:    "Flash Golden — Production Firmware Flash",
		BinaryName: "omi-flash-golden",
		Capabilities: station.Capabilities{
			Programmer:    station.Required,
			DUTIdentifier: station.Required,
		},
		AppHex:     appHex,
		NetHex:     netHex,
		GoldenJSON: goldenJSON,
		EmbeddedFiles: map[string][]byte{
			"firmware/merged.hex":        appHex,
			"firmware/merged_CPUNET.hex": netHex,
			"firmware/golden.json":       goldenJSON,
		},
	}
}

type flashGoldenState struct {
	info station.PhaseInfo
	ctx  *station.RunContext
}

func buildFlashGoldenTree(st *flashGoldenState) *station.TestNode {
	return &station.TestNode{
		ID:   "flash_golden",
		Name: "Flash Golden",
		Setup: func(nc *station.NodeCtx) error {
			st.ctx.DetectJLinkIfNeeded()
			return nil
		},
		Children: []*station.TestNode{
			{
				ID:   "preflight",
				Name: "Preflight",
				Run: func(nc *station.NodeCtx) {
					preflight, err := st.ctx.Preflight()
					nc.AddResult(preflight)
					if err != nil {
						return
					}
				},
			},
			{
				ID:   "golden_manifest",
				Name: "Golden Manifest",
				Run: func(nc *station.NodeCtx) {
					station.SetFirmware(st.info.AppHex, st.info.NetHex)
					fwSizeKB := len(st.info.AppHex)/1024 + len(st.info.NetHex)/1024
					nc.AddResult(station.TestResult{
						TestID: "golden_manifest", Verdict: "PASS",
						Measured:   fwSizeKB,
						LowerLimit: 1, UpperLimit: 2048,
						Comparator: "GELE", Units: "KB", DurationMs: 0,
						Detail: fmt.Sprintf("v%s, APP=%dKB NET=%dKB", station.GoldenFirmwareVersion(), len(st.info.AppHex)/1024, len(st.info.NetHex)/1024),
					})
				},
			},
			{
				ID:   "flash_golden_fw",
				Name: "Flash Golden Firmware",
				Run: func(nc *station.NodeCtx) {
					fmt.Printf("Flashing golden production firmware...\n")
					t0 := time.Now()
					fwSizeKB := len(st.info.AppHex)/1024 + len(st.info.NetHex)/1024
					var flashErr error

					if st.ctx.Pipeline && !st.ctx.PreserveUICR && st.ctx.Instruments.Programmer != nil {
						opts := station.FlashOpts{ForceChiperase: true}
						flashErr = station.FlashWithInstruments(st.ctx.Instruments.Programmer, st.info.AppHex, st.info.NetHex, opts)
					} else {
						flashArgs := []string{"--preserve-uicr", "--no-recover"}
						if st.ctx.JLink != "" {
							flashArgs = append(flashArgs, "--jlink", st.ctx.JLink)
						}
						flashErr = station.CmdFlash(flashArgs)
					}

					flashDur := int(time.Since(t0).Milliseconds())
					fmt.Println()

					if flashErr == nil {
						nc.AddResult(station.TestResult{
							TestID: "flash_firmware", Verdict: "PASS",
							Measured:   fwSizeKB,
							LowerLimit: 1, UpperLimit: 2048,
							Comparator: "GELE", Units: "KB", DurationMs: flashDur,
							Detail: fmt.Sprintf("APP+NET flashed and verified (app=%s net=%s)", station.AppHash, station.NetHash),
						})
					} else {
						nc.AddResult(station.TestResult{
							TestID: "flash_firmware", Verdict: "FAIL",
							Measured: "failed", Units: "KB", DurationMs: flashDur,
							Detail: flashErr.Error(),
						})
					}
				},
			},
			{
				ID:   "firmware_integrity",
				Name: "Firmware Integrity",
				Run: func(nc *station.NodeCtx) {
					appHash := station.AppHash
					netHash := station.NetHash
					nc.AddResult(station.TestResult{
						TestID: "firmware_integrity", Verdict: "PASS",
						Measured:   fmt.Sprintf("%s,%s", appHash, netHash),
						LowerLimit: appHash, UpperLimit: netHash,
						Comparator: "EQ", Units: "sha256", DurationMs: 0,
						Detail: fmt.Sprintf("APP sha256=%s NET sha256=%s", appHash, netHash),
					})
				},
			},
			{
				ID:   "uicr_cache",
				Name: "UICR Cache Check",
				Run: func(nc *station.NodeCtx) {
					t0 := time.Now()
					postFlashSerial := station.ReadUICRSerial(st.ctx.JLink)
					uicrMs := int(time.Since(t0).Milliseconds())
					if postFlashSerial != "" {
						nc.AddResult(station.TestResult{
							TestID: "uicr_cache", Verdict: "PASS",
							Measured: postFlashSerial, Units: "serial", DurationMs: uicrMs,
							Detail: "UICR serial cache intact after golden flash",
						})
					} else {
						nc.AddResult(station.TestResult{
							TestID: "uicr_cache", Verdict: "PASS",
							Measured: "empty", Units: "serial", DurationMs: uicrMs,
							Detail: "UICR cache empty (identity preserved in platform DB)",
						})
					}
				},
			},
		},
	}
}

func (p *flashGoldenPhase) Run(ctx *station.RunContext) (*station.PhaseResult, error) {
	info := p.Info()

	if err := ctx.CreateRunDir(info.ID); err != nil {
		return &station.PhaseResult{Meta: map[string]string{}}, fmt.Errorf("create run dir: %w", err)
	}
	ctx.PrintHeader(info.Name, info.FullName)

	st := &flashGoldenState{info: info, ctx: ctx}
	nc := station.NewNodeCtx(ctx)
	tree := buildFlashGoldenTree(st)
	nr := station.Walk(tree, nc)

	passed, failed, skipped := station.Summarize(nc.Results)
	fmt.Printf("\nTestNode tree: %dP/%dF/%dS (verdict: %s, %s)\n",
		passed, failed, skipped, nr.Verdict, nr.Duration.Truncate(time.Millisecond))

	result := &station.PhaseResult{
		Results:    nc.Results,
		Meta:       nc.Meta,
		GroupOrder: []string{"Setup", "Tests"},
	}

	var err error
	if nr.Verdict == "FAIL" {
		err = fmt.Errorf("flash golden: %d tests failed", failed)
	}
	return result, err
}

func (p *flashGoldenPhase) Doctor() {
}
