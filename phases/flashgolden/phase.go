package flashgolden

import (
	_ "embed"
	"fmt"
	"time"

	nrfsdk "anf-station-sdk/nrf"
	sdk "anf-station-sdk/station"
	"omi-test-station/omi"
)

//go:embed embed/merged.hex
var appHex []byte

//go:embed embed/merged_CPUNET.hex
var netHex []byte

//go:embed embed/golden.json
var goldenJSON []byte

type flashGoldenPhase struct {
	sdk.PhaseCtx
}

func New() sdk.Phase { return &flashGoldenPhase{} }

func (p *flashGoldenPhase) Info() sdk.PhaseInfo {
	return sdk.PhaseInfo{
		ID:         "flash-golden",
		Name:       "Flash Golden",
		FullName:   "Flash Golden Production Firmware",
		Stage:      "flash-golden",
		Purpose:    "Flash Golden — Production Firmware Flash",
		BinaryName: "omi-flash-golden",
		Capabilities: sdk.Capabilities{
			Programmer:    sdk.Required,
			DUTIdentifier: sdk.Required,
		},
		FirmwareImages: map[string][]byte{
			"app":         appHex,
			"net":         netHex,
			"golden.json": goldenJSON,
		},
		EmbeddedFiles: map[string][]byte{
			"firmware/merged.hex":        appHex,
			"firmware/merged_CPUNET.hex": netHex,
			"firmware/golden.json":       goldenJSON,
		},
	}
}

type flashGoldenState struct {
	info sdk.PhaseInfo
	ctx  *sdk.RunContext
}

func buildFlashGoldenTree(st *flashGoldenState) *sdk.TestNode {
	return &sdk.TestNode{
		ID:   "flash_golden",
		Name: "Flash Golden",
		Setup: func(nc *sdk.PhaseCtx) error {
			st.ctx.DetectProbeIfNeeded()
			return nil
		},
		Children: []*sdk.TestNode{
			{
				ID:   "preflight",
				Name: "Preflight",
				Run: func(nc *sdk.PhaseCtx) {
					preflight, err := st.ctx.Preflight()
					nc.AddResult(preflight)
					if err != nil {
						return
					}
				},
			},
			{
				ID:   "tests",
				Name: "Tests",
				Tag:  "tests",
				Children: []*sdk.TestNode{
					{
						ID:   "golden_manifest",
						Name: "Golden Manifest",
						Run: func(nc *sdk.PhaseCtx) {
							fwSizeKB := len(st.info.AppHex())/1024 + len(st.info.NetHex())/1024
							nc.AddResult(sdk.TestResult{
								TestID: "golden_manifest", Verdict: "PASS",
								Measured:   fwSizeKB,
								LowerLimit: 1, UpperLimit: 2048,
								Comparator: "GELE", Units: "KB", DurationMs: 0,
								Detail: fmt.Sprintf("v%s, APP=%dKB NET=%dKB", sdk.GoldenFirmwareVersion(), len(st.info.AppHex())/1024, len(st.info.NetHex())/1024),
							})
						},
					},
					{
						ID:   "flash_golden_fw",
						Name: "Flash Golden Firmware",
						Run: func(nc *sdk.PhaseCtx) {
							fmt.Printf("Flashing golden production firmware...\n")
							t0 := time.Now()
							var flashErr error

							if st.ctx.Instruments.Programmer != nil {
								opts := sdk.FlashOpts{RecoverDebug: true}
								if st.ctx.Pipeline {
									opts.PreResetUICR = omi.UICRIdentityWrites(st.ctx.PipelineSerial, sdk.BoardRev)
								} else {
									preFlashID := nrfsdk.ReadUICRIdentityViaInstrument(st.ctx.Instruments.Programmer)
									serial := preFlashID.Serial
									if serial == "" && st.ctx.Identity != nil {
										serial = st.ctx.Identity.Serial
									}
									opts.PreResetUICR = omi.UICRIdentityWrites(serial, sdk.BoardRev)
								}
								fr, ferr := nrfsdk.FlashWithInstruments(st.ctx.Instruments.Programmer, st.info.AppHex(), st.info.NetHex(), opts)
								if fr != nil && (fr.RecoverApp || fr.RecoverNet) {
									nc.AddResult(sdk.TestResult{
										TestID: "recover", Verdict: "PASS",
										Measured: fr.RecoverMs, UpperLimit: 300000, Comparator: "LE", Units: "ms",
										DurationMs: fr.RecoverMs, Detail: fr.RecoverDetail,
										StartMs: fr.RecoverStartMs, EndMs: fr.RecoverEndMs,
									})
								}
								flashErr = ferr
							} else {
								flashArgs := []string{"--preserve-uicr", "--no-recover"}
								if st.ctx.ProbeSerial != "" {
									flashArgs = append(flashArgs, "--jlink", st.ctx.ProbeSerial)
								}
								flashErr = nrfsdk.CmdFlash(flashArgs)
							}

							flashDur := int(time.Since(t0).Milliseconds())
							fmt.Println()

							if flashErr == nil {
								nc.AddResult(sdk.TestResult{
									TestID: "flash_golden_fw", Verdict: "PASS",
									Measured:   float64(flashDur) / 1000.0,
									LowerLimit: 0.1, UpperLimit: 120.0,
									Comparator: "GELE", Units: "s", DurationMs: flashDur,
									Detail: fmt.Sprintf("APP+NET flashed and verified (app=%s net=%s)", sdk.AppHash, sdk.NetHash),
								})
							} else {
								nc.AddResult(sdk.TestResult{
									TestID: "flash_golden_fw", Verdict: "FAIL",
									Measured: "failed", Units: "s", DurationMs: flashDur,
									Detail: flashErr.Error(),
								})
							}
						},
					},
					{
						ID:   "uicr_restore",
						Name: "UICR Restore",
						Children: []*sdk.TestNode{
							{
								ID:   "uicr_write",
								Name: "UICR Serial",
								Run: func(nc *sdk.PhaseCtx) {
									serial := st.ctx.PipelineSerial
									if serial == "" {
										t0 := time.Now()
										postFlashSerial := nrfsdk.ReadUICRSerialViaInstrument(st.ctx.Instruments.Programmer)
										ms := int(time.Since(t0).Milliseconds())
										if postFlashSerial != "" {
											nc.AddResult(sdk.TestResult{
												TestID: "uicr_write", Verdict: "PASS",
												Measured: postFlashSerial, Units: "serial", DurationMs: ms,
												Detail: "UICR serial intact after golden flash",
											})
										} else {
											nc.AddResult(sdk.TestResult{
												TestID: "uicr_write", Verdict: "PASS",
												Measured: "empty", Units: "serial", DurationMs: ms,
												Detail: "UICR empty — standalone mode, identity in platform DB",
											})
										}
										return
									}

									t0 := time.Now()
									fmt.Printf("  Restoring UICR serial: %s\n", serial)
									if err := nrfsdk.WriteUICRSerialViaInstrument(st.ctx.Instruments.Programmer, serial); err != nil {
										nc.AddResult(sdk.TestResult{
											TestID: "uicr_write", Verdict: "FAIL",
											DurationMs: int(time.Since(t0).Milliseconds()),
											Detail:     fmt.Sprintf("UICR serial write failed: %v", err),
										})
										return
									}

									readback := nrfsdk.ReadUICRSerialViaInstrument(st.ctx.Instruments.Programmer)
									if readback != serial {
										nc.AddResult(sdk.TestResult{
											TestID: "uicr_write", Verdict: "FAIL",
											Measured: readback, LowerLimit: serial, UpperLimit: serial,
											Comparator: "EQ", Units: "serial",
											DurationMs: int(time.Since(t0).Milliseconds()),
											Detail:     fmt.Sprintf("UICR readback mismatch: got %q, expected %q", readback, serial),
										})
										return
									}
									nc.AddResult(sdk.TestResult{
										TestID: "uicr_write", Verdict: "PASS",
										Measured: readback, LowerLimit: serial, UpperLimit: serial,
										Comparator: "EQ", Units: "serial",
										DurationMs: int(time.Since(t0).Milliseconds()),
										Detail:     "UICR serial restored and verified",
									})
								},
							},
							{
								ID:   "uicr_board_rev",
								Name: "UICR Board Rev",
								Run: func(nc *sdk.PhaseCtx) {
									if sdk.BoardRev == "" {
										nc.AddResult(sdk.TestResult{
											TestID: "uicr_board_rev", Verdict: "SKIP", Optional: true,
											Detail: "No board revision configured",
										})
										return
									}
									t0 := time.Now()
									readback := nrfsdk.ReadUICRBoardRevViaInstrument(st.ctx.Instruments.Programmer)
									ms := int(time.Since(t0).Milliseconds())
									if readback == sdk.BoardRev {
										nc.AddResult(sdk.TestResult{
											TestID: "uicr_board_rev", Verdict: "PASS",
											Measured: readback, LowerLimit: sdk.BoardRev, UpperLimit: sdk.BoardRev,
											Comparator: "EQ", Units: "rev", DurationMs: ms,
											Detail: "UICR board revision verified",
										})
									} else {
										nc.AddResult(sdk.TestResult{
											TestID: "uicr_board_rev", Verdict: "FAIL",
											Measured: readback, LowerLimit: sdk.BoardRev, UpperLimit: sdk.BoardRev,
											Comparator: "EQ", Units: "rev", DurationMs: ms,
											Detail: fmt.Sprintf("expected %q, got %q (written pre-reset)", sdk.BoardRev, readback),
										})
									}
								},
							},
						},
					},
					// Shipping gate — verify serial is present
					{
						ID:   "shipping_gate",
						Name: "Shipping Gate",
						Run: func(nc *sdk.PhaseCtx) {
							t0 := time.Now()
							actual := nrfsdk.ReadUICRSerialViaInstrument(st.ctx.Instruments.Programmer)
							ms := int(time.Since(t0).Milliseconds())
							expected := st.ctx.PipelineSerial

							if actual == "" {
								nc.AddResult(sdk.TestResult{
									TestID: "shipping_gate", Verdict: "FAIL",
									Measured: "empty", Units: "serial", DurationMs: ms,
									Detail: "UICR serial empty — device cannot ship without identity",
								})
								return
							}
							if expected != "" && actual != expected {
								nc.AddResult(sdk.TestResult{
									TestID: "shipping_gate", Verdict: "FAIL",
									Measured: actual, LowerLimit: expected, UpperLimit: expected,
									Comparator: "EQ", Units: "serial", DurationMs: ms,
									Detail: fmt.Sprintf("UICR serial mismatch: got %q, expected %q", actual, expected),
								})
								return
							}
							if expected != "" {
								nc.AddResult(sdk.TestResult{
									TestID: "shipping_gate", Verdict: "PASS",
									Measured: actual, LowerLimit: expected, UpperLimit: expected,
									Comparator: "EQ", Units: "serial", DurationMs: ms,
									Detail: fmt.Sprintf("%s serial verified", actual),
								})
							} else {
								nc.AddResult(sdk.TestResult{
									TestID: "shipping_gate", Verdict: "PASS",
									Measured: actual, Units: "serial", DurationMs: ms,
									Detail: fmt.Sprintf("%s serial present (standalone)", actual),
								})
							}
						},
					},
				}},
		},
	}
}

func (p *flashGoldenPhase) Run(ctx *sdk.RunContext) error {
	info := p.Info()
	p.PhaseCtx.Init(ctx)
	p.PhaseName = info.Name

	if len(info.GoldenJSON()) > 0 {
		if err := sdk.VerifyGoldenManifest(info.GoldenJSON(), info.AppHex(), info.NetHex()); err != nil {
			return fmt.Errorf("golden integrity: %w", err)
		}
	}
	sdk.SetFirmwareWithHashes(info.AppHex(), info.NetHex())
	// build vars already in SDK

	if err := ctx.CreateRunDir(info.ID); err != nil {
		return fmt.Errorf("create run dir: %w", err)
	}
	ctx.PrintHeader(info.Name, info.FullName)

	st := &flashGoldenState{info: info, ctx: ctx}
	tree := buildFlashGoldenTree(st)
	nr := sdk.Walk(tree, &p.PhaseCtx)

	passed, failed, skipped := sdk.Summarize(p.Results)
	fmt.Printf("\nTestNode tree: %dP/%dF/%dS (verdict: %s, %s)\n",
		passed, failed, skipped, nr.Verdict, nr.Duration.Truncate(time.Millisecond))

	if nr.Verdict == "FAIL" {
		return fmt.Errorf("flash golden: %d tests failed", failed)
	}
	return nil
}

func (p *flashGoldenPhase) Doctor() {
}
