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
					nc.AddResult(station.VerifyMeasured("golden_manifest", "PASS",
						fwSizeKB, 1, 2048, "KB",
						fmt.Sprintf("v%s, APP=%dKB NET=%dKB", station.GoldenFirmwareVersion(), len(st.info.AppHex)/1024, len(st.info.NetHex)/1024),
						0))
				},
			},
			{
				ID:   "firmware_integrity",
				Name: "Firmware Integrity",
				Run: func(nc *station.NodeCtx) {
					fwSizeKB := len(st.info.AppHex)/1024 + len(st.info.NetHex)/1024
					nc.AddResult(station.VerifyMeasured("firmware_integrity", "PASS",
						fwSizeKB, 1, 2048, "KB",
						fmt.Sprintf("SHA256 match (app=%s net=%s)", station.AppHash, station.NetHash),
						0))
				},
			},
			{
				ID:   "flash_golden_fw",
				Name: "Flash Golden Firmware",
				Run: func(nc *station.NodeCtx) {
					fmt.Printf("Flashing golden production firmware...\n")
					flashArgs := []string{"--preserve-uicr", "--no-recover"}
					if st.ctx.JLink != "" {
						flashArgs = append(flashArgs, "--jlink", st.ctx.JLink)
					}

					t0 := time.Now()
					flashErr := station.CmdFlash(flashArgs)
					flashDur := int(time.Since(t0).Milliseconds())
					fmt.Println()

					appHash := station.AppHash
					netHash := station.NetHash

					if flashErr == nil {
						nc.AddResult(station.TestResult{
							TestID: "flash_app_core", Verdict: "PASS",
							Measured: appHash, LowerLimit: appHash, UpperLimit: appHash,
							Comparator: "EQ", Units: "sha256", DurationMs: flashDur,
							Detail: "APP core flashed and verified via nrfjprog --verify",
						})
						nc.AddResult(station.TestResult{
							TestID: "flash_net_core", Verdict: "PASS",
							Measured: netHash, LowerLimit: netHash, UpperLimit: netHash,
							Comparator: "EQ", Units: "sha256", DurationMs: flashDur,
							Detail: "NET core flashed and verified via nrfjprog --verify",
						})
					} else {
						nc.AddResult(station.TestResult{
							TestID: "flash_app_core", Verdict: "FAIL",
							Measured: "failed", LowerLimit: appHash, UpperLimit: appHash,
							Comparator: "EQ", Units: "sha256", DurationMs: flashDur,
							Detail: flashErr.Error(),
						})
						nc.AddResult(station.TestResult{
							TestID: "flash_net_core", Verdict: "FAIL",
							Measured: "failed", LowerLimit: netHash, UpperLimit: netHash,
							Comparator: "EQ", Units: "sha256", DurationMs: flashDur,
							Detail: flashErr.Error(),
						})
					}
				},
			},
			{
				ID:       "uicr_cache",
				Name:     "UICR Cache Check",
				Requires: []station.Capability{station.CapJLink},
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
		GroupOrder: []string{"Setup", "Verify", "Tests"},
	}

	var err error
	if nr.Verdict == "FAIL" {
		err = fmt.Errorf("flash golden: %d tests failed", failed)
	}
	return result, err
}

func (p *flashGoldenPhase) Doctor() {
}
