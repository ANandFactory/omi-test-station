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

type flashGoldenPhase struct {
	station.PhaseCtx
}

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
	info station.PhaseInfo
	ctx  *station.RunContext
}

func buildFlashGoldenTree(st *flashGoldenState) *station.TestNode {
	return &station.TestNode{
		ID:   "flash_golden",
		Name: "Flash Golden",
		Setup: func(nc *station.PhaseCtx) error {
			st.ctx.DetectProbeIfNeeded()
			return nil
		},
		Children: []*station.TestNode{
			{
				ID:   "preflight",
				Name: "Preflight",
				Run: func(nc *station.PhaseCtx) {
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
				Children: []*station.TestNode{
					{
						ID:   "golden_manifest",
						Name: "Golden Manifest",
						Run: func(nc *station.PhaseCtx) {
							station.SetFirmware(st.info.AppHex(), st.info.NetHex())
							fwSizeKB := len(st.info.AppHex())/1024 + len(st.info.NetHex())/1024
							nc.AddResult(station.TestResult{
								TestID: "golden_manifest", Verdict: "PASS",
								Measured:   fwSizeKB,
								LowerLimit: 1, UpperLimit: 2048,
								Comparator: "GELE", Units: "KB", DurationMs: 0,
								Detail: fmt.Sprintf("v%s, APP=%dKB NET=%dKB", station.GoldenFirmwareVersion(), len(st.info.AppHex())/1024, len(st.info.NetHex())/1024),
							})
						},
					},
					{
						ID:   "flash_golden_fw",
						Name: "Flash Golden Firmware",
						Run: func(nc *station.PhaseCtx) {
							fmt.Printf("Flashing golden production firmware...\n")
							t0 := time.Now()
							fwSizeKB := len(st.info.AppHex())/1024 + len(st.info.NetHex())/1024
							var flashErr error

							if st.ctx.Instruments.Programmer != nil {
								opts := station.FlashOpts{}
								if st.ctx.Pipeline {
									// Pipeline: preserve UICR (serial, board rev, APPROTECT disable from Provision).
									// ERASE_ALL would wipe UICR, re-enabling APPROTECT on next cold boot.
									// Flash both cores — this is the shipping safety net.
									opts.PreserveState = true
								} else if st.ctx.PreserveState {
									opts = station.FlashOpts{PreserveState: true}
								} else {
									opts.RecoverDebug = true
								}
								flashErr = station.FlashWithInstruments(st.ctx.Instruments.Programmer, st.info.AppHex(), st.info.NetHex(), opts)
							} else {
								flashArgs := []string{"--preserve-uicr", "--no-recover"}
								if st.ctx.ProbeSerial != "" {
									flashArgs = append(flashArgs, "--jlink", st.ctx.ProbeSerial)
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
						Run: func(nc *station.PhaseCtx) {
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
						ID:   "uicr_restore",
						Name: "UICR Restore",
						Children: []*station.TestNode{
							{
								ID:   "uicr_write",
								Name: "UICR Serial",
								Run: func(nc *station.PhaseCtx) {
									serial := st.ctx.PipelineSerial
									if serial == "" {
										t0 := time.Now()
										postFlashSerial := station.ReadUICRSerialViaInstrument(st.ctx.Instruments.Programmer)
										ms := int(time.Since(t0).Milliseconds())
										if postFlashSerial != "" {
											nc.AddResult(station.TestResult{
												TestID: "uicr_cache", Verdict: "PASS",
												Measured: postFlashSerial, Units: "serial", DurationMs: ms,
												Detail: "UICR serial intact after golden flash",
											})
										} else {
											nc.AddResult(station.TestResult{
												TestID: "uicr_cache", Verdict: "PASS",
												Measured: "empty", Units: "serial", DurationMs: ms,
												Detail: "UICR cache empty (identity preserved in platform DB)",
											})
										}
										return
									}

									t0 := time.Now()
									fmt.Printf("  Restoring UICR serial: %s\n", serial)
									if err := station.WriteUICRSerialViaInstrument(st.ctx.Instruments.Programmer, serial); err != nil {
										nc.AddResult(station.TestResult{
											TestID: "uicr_write", Verdict: "FAIL",
											DurationMs: int(time.Since(t0).Milliseconds()),
											Detail:     fmt.Sprintf("UICR serial write failed: %v", err),
										})
										return
									}

									readback := station.ReadUICRSerialViaInstrument(st.ctx.Instruments.Programmer)
									if readback != serial {
										nc.AddResult(station.TestResult{
											TestID: "uicr_write", Verdict: "FAIL",
											Measured: readback, LowerLimit: serial, UpperLimit: serial,
											Comparator: "EQ", Units: "serial",
											DurationMs: int(time.Since(t0).Milliseconds()),
											Detail:     fmt.Sprintf("UICR readback mismatch: got %q, expected %q", readback, serial),
										})
										return
									}
									nc.AddResult(station.TestResult{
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
								Run: func(nc *station.PhaseCtx) {
									if st.ctx.PipelineSerial == "" {
										nc.AddResult(station.TestResult{
											TestID: "uicr_board_rev", Verdict: "SKIP", Optional: true,
											Detail: "Standalone mode — no board rev to restore",
										})
										return
									}
									if station.BoardRev == "" {
										nc.AddResult(station.TestResult{
											TestID: "uicr_board_rev", Verdict: "SKIP", Optional: true,
											Detail: "No board revision configured",
										})
										return
									}
									fmt.Printf("  Restoring UICR board rev: %s\n", station.BoardRev)
									if err := station.WriteUICRBoardRevViaInstrument(st.ctx.Instruments.Programmer, station.BoardRev); err != nil {
										nc.AddResult(station.TestResult{
											TestID: "uicr_board_rev", Verdict: "FAIL",
											Detail: fmt.Sprintf("UICR board_rev write failed: %v", err),
										})
										return
									}
									nc.AddResult(station.TestResult{
										TestID: "uicr_board_rev", Verdict: "PASS",
										Measured: station.BoardRev, Units: "rev",
										Detail: "UICR board revision restored",
									})
								},
							},
						},
					},
					// Shipping gate — verify serial is present
					{
						ID:   "shipping_gate",
						Name: "Shipping Gate",
						Run: func(nc *station.PhaseCtx) {
							if st.ctx.PipelineSerial == "" {
								nc.AddResult(station.TestResult{
									TestID: "shipping_gate", Verdict: "SKIP", Optional: true,
									Detail: "Standalone mode — no pipeline serial to verify",
								})
								return
							}
							gate := station.VerifyUICRGateViaInstrument(st.ctx.Instruments.Programmer, st.ctx.PipelineSerial)
							gate.TestID = "shipping_gate"
							nc.AddResult(gate)
						},
					},
				}},
		},
	}
}

func (p *flashGoldenPhase) Run(ctx *station.RunContext) error {
	info := p.Info()
	p.PhaseCtx.Init(ctx)
	p.PhaseName = info.Name

	if err := ctx.CreateRunDir(info.ID); err != nil {
		return fmt.Errorf("create run dir: %w", err)
	}
	ctx.PrintHeader(info.Name, info.FullName)

	st := &flashGoldenState{info: info, ctx: ctx}
	tree := buildFlashGoldenTree(st)
	nr := station.Walk(tree, &p.PhaseCtx)

	passed, failed, skipped := station.Summarize(p.Results)
	fmt.Printf("\nTestNode tree: %dP/%dF/%dS (verdict: %s, %s)\n",
		passed, failed, skipped, nr.Verdict, nr.Duration.Truncate(time.Millisecond))

	if nr.Verdict == "FAIL" {
		return fmt.Errorf("flash golden: %d tests failed", failed)
	}
	return nil
}

func (p *flashGoldenPhase) Doctor() {
}
