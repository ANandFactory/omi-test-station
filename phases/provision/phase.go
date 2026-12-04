package provision

import (
	"context"
	"fmt"
	"time"

	anf "anandfactory/sdk"
	"omi-test-station/station"
)

type provisionPhase struct{}

func New() station.Phase { return &provisionPhase{} }

func (p *provisionPhase) Info() station.PhaseInfo {
	return station.PhaseInfo{
		ID:         "provision",
		Name:       "Provision",
		FullName:   "Device Provisioning",
		Stage:      "provision",
		Purpose:    "Provision — Device Identity + Serial Number Assignment",
		BinaryName: "omi-provision",
		Capabilities: station.Capabilities{
			Programmer:    station.Required,
			DUTIdentifier: station.Required,
		},
		RequiresFullErase: true,
	}
}

func (p *provisionPhase) Run(ctx *station.RunContext) (*station.PhaseResult, error) {
	info := p.Info()
	result := &station.PhaseResult{
		Meta:       map[string]string{},
		GroupOrder: []string{"Tests"},
	}

	ctx.DetectProbeIfNeeded()

	if err := ctx.CreateRunDir(info.ID); err != nil {
		return result, fmt.Errorf("create run dir: %w", err)
	}
	ctx.PrintHeader(info.Name, info.FullName)

	nc := station.NewNodeCtx(ctx)
	st := &provisionState{ctx: ctx}
	tree := buildProvisionTree(st)
	nr := station.Walk(tree, nc)

	result.Results = nc.Results
	result.Meta = nc.Meta

	if chipUID := nc.Meta["chip_uid"]; chipUID != "" {
		if serial := nc.Meta["provision_serial"]; serial != "" {
			station.SaveCachedDevice(station.CachedDevice{
				ChipUID:    chipUID,
				Serial:     serial,
				DeviceUUID: nc.Meta["device_uuid"],
				CachedAt:   time.Now().UTC().Format(time.RFC3339),
			})
		}
	}

	if nr.Verdict == "FAIL" {
		return result, fmt.Errorf("provision failed")
	}
	return result, nil
}

func (p *provisionPhase) Teardown() {}

func (p *provisionPhase) Doctor() {
	checkDeps()
}

type provisionState struct {
	ctx              *station.RunContext
	jlink            string
	prog             station.Programmer
	existingSerial   string
	existingBoardRev string
	chipUID          string
	ficrInfo         station.HardwareIDs
	serial           string
	deviceUUID       string
}

func buildProvisionTree(st *provisionState) *station.TestNode {
	return &station.TestNode{
		ID:   "provision",
		Name: "Device Provisioning",
		Setup: func(nc *station.NodeCtx) error {
			fmt.Printf("=== Device Provisioning ===\n")
			fmt.Printf("  Program: %s\n", station.ProgramVersionString())
			fmt.Printf("  Station: %s\n", station.StationVersionString())
			fmt.Println()

			st.jlink = st.ctx.ProbeSerial
			if st.jlink == "" {
				st.jlink, _ = station.DetectProbe()
			}
			if st.jlink == "" {
				return fmt.Errorf("no J-Link probe detected")
			}
			st.prog = st.ctx.Instruments.Programmer

			st.existingSerial = station.ReadUICRSerialViaInstrument(st.prog)
			st.existingBoardRev = station.ReadUICRBoardRevViaInstrument(st.prog)
			return nil
		},
		Teardown: func(nc *station.NodeCtx) {
			if st.chipUID != "" && st.serial != "" {
				fmt.Printf("\n  Provisioning complete: %s → %s\n", st.chipUID, st.serial)
			}
		},
		Children: []*station.TestNode{
			// Step 1: Validate board revision (re-provision safety check)
			{
				ID:   "validate_board_rev",
				Name: "Validate Board Rev",
				Run: func(nc *station.NodeCtx) {
					if station.BoardRev == "" || st.existingBoardRev == "" {
						return
					}
					if st.existingBoardRev != station.BoardRev {
						nc.AddResult(station.TestResult{
							TestID: "validate_board_rev", Verdict: "FAIL", Group: "Tests",
							Measured: st.existingBoardRev, LowerLimit: station.BoardRev, UpperLimit: station.BoardRev,
							Comparator: "EQ", Units: "rev",
							Detail: fmt.Sprintf("device has rev %q but binary expects %q", st.existingBoardRev, station.BoardRev),
						})
						return
					}
					nc.AddResult(station.TestResult{
						TestID: "validate_board_rev", Verdict: "PASS", Group: "Tests",
						Measured: st.existingBoardRev, LowerLimit: station.BoardRev, UpperLimit: station.BoardRev,
						Comparator: "EQ", Units: "rev",
						Detail: fmt.Sprintf("device rev %s matches expected", st.existingBoardRev),
					})
				},
			},

			// Step 2: Recover APP core
			{
				ID:   "recover",
				Name: "Recover APP Core",
				Run: func(nc *station.NodeCtx) {
					t0 := time.Now()
					fmt.Println("Recovering application core...")
					err := st.prog.Recover("CP_APPLICATION")
					if err != nil {
						nc.AddResult(station.TestResult{
							TestID: "recover", Verdict: "FAIL", Group: "Tests",
							Detail: fmt.Sprintf("App core recover failed: %v", err),
						})
						return
					}
					recoverMs := int(time.Since(t0).Milliseconds())
					nc.AddResult(station.TestResult{
						TestID: "recover", Verdict: "PASS", Group: "Tests",
						Measured: recoverMs, UpperLimit: 300000, Comparator: "LE", Units: "ms",
						DurationMs: recoverMs,
						Detail:     "OK",
					})
				},
			},

			// Step 3: Disable SECUREAPPROTECT + APPROTECT in UICR
			// nRF5340 UICR_S: APPROTECT at offset 0x000, SECUREAPPROTECT at offset 0x01C
			{
				ID:   "disable_approtect",
				Name: "Disable APPROTECT",
				Run: func(nc *station.NodeCtx) {
					// Check if UICR already has the disable values (erase+unlock sets them)
					alreadyDone := true
					for _, addr := range []uint32{0x00FF8000, 0x00FF801C} {
						data, err := st.prog.ReadMemory(addr, 4)
						if err != nil || len(data) < 4 {
							alreadyDone = false
							break
						}
						val := uint32(data[0]) | uint32(data[1])<<8 | uint32(data[2])<<16 | uint32(data[3])<<24
						if val != 0x50FA50FA {
							alreadyDone = false
							break
						}
					}
					if alreadyDone {
						fmt.Println("  APPROTECT already disabled in UICR — skipping writes")
					} else {
						// CTRLAP registers — temporarily unlock debug port (best-effort)
						for _, addr := range []uint32{0x50004000, 0x50004004} {
							st.prog.WriteMemory(addr, 0x50FA50FA)
						}
						// UICR registers — persist across reset
						for _, addr := range []uint32{0x00FF8000, 0x00FF801C} {
							if err := st.prog.WriteMemory(addr, 0x50FA50FA); err != nil {
								nc.AddResult(station.TestResult{
									TestID: "disable_approtect", Verdict: "FAIL", Group: "Tests",
									Detail: fmt.Sprintf("UICR APPROTECT disable at 0x%08X failed: %v", addr, err),
								})
								return
							}
						}
						st.prog.Reset()
						time.Sleep(1 * time.Second)
					}
				},
			},

			// Step 4: Read chip UID from FICR
			{
				ID:   "read_chip_uid",
				Name: "Read Chip UID",
				Run: func(nc *station.NodeCtx) {
					t0 := time.Now()
					st.chipUID = station.ReadChipUIDViaInstrument(st.prog)
					uidMs := int(time.Since(t0).Milliseconds())
					if st.chipUID == "" {
						nc.AddResult(station.TestResult{
							TestID: "read_chip_uid", Verdict: "FAIL", Group: "Tests",
							Detail: "Cannot read FICR.INFO.DEVICEID",
						})
						return
					}
					nc.AddResult(station.TestResult{
						TestID: "read_chip_uid", Verdict: "PASS", Group: "Tests",
						Measured: uidMs, UpperLimit: 300000, Comparator: "LE", Units: "ms",
						DurationMs: uidMs,
						Detail:     st.chipUID,
					})
					nc.Meta["chip_uid"] = st.chipUID
					nc.Meta["device_id"] = st.chipUID
				},
			},

			// Step 5: Read FICR hardware info
			{
				ID:   "read_ficr_info",
				Name: "Read FICR Info",
				Run: func(nc *station.NodeCtx) {
					t0 := time.Now()
					st.ficrInfo = station.ReadFICRInfoViaInstrument(st.prog)
					if st.existingSerial != "" {
						st.ficrInfo.Serial = st.existingSerial
					}
					ficrFields := 0
					if st.ficrInfo.ChipFamily != "" {
						ficrFields++
					}
					if st.ficrInfo.ChipVariant != "" {
						ficrFields++
					}
					if st.ficrInfo.ChipPackage != "" {
						ficrFields++
					}
					if st.ficrInfo.BTAddr != "" {
						ficrFields++
					}
					if st.ficrInfo.ChipUID != "" {
						ficrFields++
					}
					ficrMs := int(time.Since(t0).Milliseconds())
					nc.AddResult(station.TestResult{
						TestID: "read_ficr_info", Verdict: "PASS", Group: "Tests",
						Measured: ficrMs, UpperLimit: 300000, Comparator: "LE", Units: "ms",
						DurationMs: ficrMs,
						Detail:     fmt.Sprintf("%d fields", ficrFields),
					})

					fmt.Printf("  Chip UID:  %s\n", st.chipUID)
					if st.existingSerial != "" {
						fmt.Printf("  Previous:  %s (re-provisioning)\n", st.existingSerial)
					} else {
						fmt.Printf("  Status:    new device\n")
					}
				},
			},

			// Step 6: Call platform API to mint serial
			{
				ID:   "provision_api",
				Name: "Provision API",
				Run: func(nc *station.NodeCtx) {
					t0 := time.Now()
					client := station.Platform()
					if client == nil {
						nc.AddResult(station.TestResult{
							TestID: "provision_api", Verdict: "FAIL", Group: "Tests",
							Detail: "No platform client — ANF_TOKEN not set",
						})
						return
					}

					stationUUID := station.ANFStationUUID
					if stationUUID == "" {
						stationUUID = station.StationID
					}

					hwIDs := map[string]string{
						"chip_uid": st.chipUID,
					}
					if st.ficrInfo.ChipFamily != "" {
						hwIDs["ficr_part"] = st.ficrInfo.ChipFamily
					}
					if st.ficrInfo.ChipVariant != "" {
						hwIDs["ficr_variant"] = st.ficrInfo.ChipVariant
					}
					if st.ficrInfo.ChipPackage != "" {
						hwIDs["ficr_package"] = st.ficrInfo.ChipPackage
					}
					if st.ficrInfo.BTAddr != "" {
						hwIDs["bt_addr"] = st.ficrInfo.BTAddr
					}
					if station.BoardRev != "" {
						hwIDs["board_rev"] = station.BoardRev
					} else if st.existingBoardRev != "" {
						hwIDs["board_rev"] = st.existingBoardRev
					}

					params := anf.ProvisionParams{
						ProductID:    station.ANFProductID,
						PersistentID: st.chipUID,
						RevisionID:   station.ANFRevisionID,
						ProgramID:    station.ANFProgramID,
						HardwareIDs:  hwIDs,
					}

					provResult, err := client.StationProvision(context.Background(), stationUUID, params)
					apiMs := int(time.Since(t0).Milliseconds())
					if err != nil {
						nc.AddResult(station.TestResult{
							TestID: "provision_api", Verdict: "FAIL", Group: "Tests",
							Measured: apiMs, UpperLimit: 300000, Comparator: "LE", Units: "ms",
							DurationMs: apiMs, Detail: fmt.Sprintf("API call failed: %v", err),
						})
						return
					}

					st.serial = provResult.Serial
					if st.serial == "" && provResult.Device != nil {
						st.serial = provResult.Device.Serial
					}
					if st.serial == "" {
						nc.AddResult(station.TestResult{
							TestID: "provision_api", Verdict: "FAIL", Group: "Tests",
							Detail: "API returned empty serial",
						})
						return
					}

					if provResult.Device != nil {
						st.deviceUUID = provResult.Device.ID
					}

					nc.AddResult(station.TestResult{
						TestID: "provision_api", Verdict: "PASS", Group: "Tests",
						Measured: apiMs, UpperLimit: 300000, Comparator: "LE", Units: "ms",
						DurationMs: apiMs,
						Detail:     fmt.Sprintf("serial=%s", st.serial),
					})

					nc.Meta["provision_serial"] = st.serial
					nc.Meta["device_uuid"] = st.deviceUUID
					if provResult.ActivationCode != "" {
						nc.Meta["activation_code"] = provResult.ActivationCode
					}

					fmt.Printf("  Serial:    %s\n", st.serial)
					fmt.Printf("  Device:    %s\n", st.deviceUUID)
				},
			},

			// Step 7: Write serial to UICR
			{
				ID:   "write_serial",
				Name: "Write Serial",
				Run: func(nc *station.NodeCtx) {
					t0 := time.Now()
					if err := station.WriteUICRSerialViaInstrument(st.prog, st.serial); err != nil {
						writeMs := int(time.Since(t0).Milliseconds())
						nc.AddResult(station.TestResult{
							TestID: "write_serial", Verdict: "FAIL", Group: "Tests",
							Measured: writeMs, UpperLimit: 300000, Comparator: "LE", Units: "ms",
							DurationMs: writeMs, Detail: fmt.Sprintf("UICR write failed: %v", err),
						})
						return
					}
					writeMs := int(time.Since(t0).Milliseconds())
					nc.AddResult(station.TestResult{
						TestID: "write_serial", Verdict: "PASS", Group: "Tests",
						Measured: writeMs, UpperLimit: 300000, Comparator: "LE", Units: "ms",
						DurationMs: writeMs,
						Detail:     fmt.Sprintf("%s -> UICR.CUSTOMER", st.serial),
					})
				},
			},

			// Step 8: Verify serial readback
			{
				ID:   "verify_serial",
				Name: "Verify Serial",
				Run: func(nc *station.NodeCtx) {
					t0 := time.Now()
					readback := station.ReadUICRSerialViaInstrument(st.prog)
					verifyMs := int(time.Since(t0).Milliseconds())
					if readback != st.serial {
						nc.AddResult(station.TestResult{
							TestID: "verify_serial", Verdict: "FAIL", Group: "Tests",
							Measured: readback, LowerLimit: st.serial, UpperLimit: st.serial,
							Comparator: "EQ", Units: "serial", DurationMs: verifyMs,
							Detail: fmt.Sprintf("readback mismatch: got %q, expected %q", readback, st.serial),
						})
						return
					}
					nc.AddResult(station.TestResult{
						TestID: "verify_serial", Verdict: "PASS", Group: "Tests",
						Measured: readback, LowerLimit: st.serial, UpperLimit: st.serial,
						Comparator: "EQ", Units: "serial", DurationMs: verifyMs,
						Detail: fmt.Sprintf("readback=%s, expected=%s", readback, st.serial),
					})
				},
			},

			// Step 9: Write board revision to UICR
			{
				ID:   "write_board_rev",
				Name: "Write Board Rev",
				Run: func(nc *station.NodeCtx) {
					if station.BoardRev == "" {
						if st.existingBoardRev != "" {
							nc.Meta["board_rev"] = st.existingBoardRev
							fmt.Printf("  Board Rev: %s (from UICR)\n", st.existingBoardRev)
						}
						return
					}

					t0 := time.Now()
					if err := station.WriteUICRBoardRevViaInstrument(st.prog, station.BoardRev); err != nil {
						revMs := int(time.Since(t0).Milliseconds())
						nc.AddResult(station.TestResult{
							TestID: "write_board_rev", Verdict: "FAIL", Group: "Tests",
							Measured: revMs, UpperLimit: 300000, Comparator: "LE", Units: "ms",
							DurationMs: revMs, Detail: fmt.Sprintf("UICR board rev write failed: %v", err),
						})
						return
					}
					revMs := int(time.Since(t0).Milliseconds())

					revReadback := station.ReadUICRBoardRevViaInstrument(st.prog)
					if revReadback != station.BoardRev {
						nc.AddResult(station.TestResult{
							TestID: "write_board_rev", Verdict: "FAIL", Group: "Tests",
							Measured: revReadback, LowerLimit: station.BoardRev, UpperLimit: station.BoardRev,
							Comparator: "EQ", Units: "rev", DurationMs: revMs,
							Detail: fmt.Sprintf("board rev readback mismatch: got %q, expected %q", revReadback, station.BoardRev),
						})
						return
					}
					nc.AddResult(station.TestResult{
						TestID: "write_board_rev", Verdict: "PASS", Group: "Tests",
						Measured: revReadback, LowerLimit: station.BoardRev, UpperLimit: station.BoardRev,
						Comparator: "EQ", Units: "rev", DurationMs: revMs,
						Detail: fmt.Sprintf("%s -> UICR.CUSTOMER+32", station.BoardRev),
					})
					nc.Meta["board_rev"] = station.BoardRev
					fmt.Printf("  Board Rev: %s\n", station.BoardRev)
				},
			},
		},
	}
}

func checkDeps() {
	station.CheckNrfutilDoctor()
	station.CheckPython()
	station.CheckJLink()
}
