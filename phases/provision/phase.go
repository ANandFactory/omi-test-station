package provision

import (
	"context"
	"fmt"
	"time"

	anf "anandfactory/sdk"
	"omi-test-station/station"
)

type provisionPhase struct {
	station.PhaseCtx
}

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

func (p *provisionPhase) Run(ctx *station.RunContext) error {
	info := p.Info()
	p.PhaseCtx.Init(ctx)
	p.PhaseName = info.Name

	ctx.DetectProbeIfNeeded()

	if err := ctx.CreateRunDir(info.ID); err != nil {
		return fmt.Errorf("create run dir: %w", err)
	}
	ctx.PrintHeader(info.Name, info.FullName)

	st := &provisionState{ctx: ctx}

	var tree *station.TestNode
	if ctx.PreserveState {
		tree = buildReprovisionTree(st)
	} else {
		tree = buildProvisionTree(st)
	}
	nr := station.Walk(tree, &p.PhaseCtx)

	if chipUID := p.Meta["chip_uid"]; chipUID != "" {
		if serial := p.Meta["provision_serial"]; serial != "" {
			station.SaveCachedDevice(station.CachedDevice{
				ChipUID:    chipUID,
				Serial:     serial,
				DeviceUUID: p.Meta["device_uuid"],
				CachedAt:   time.Now().UTC().Format(time.RFC3339),
			})
		}
	}

	if nr.Verdict == "FAIL" {
		return fmt.Errorf("provision failed")
	}
	return nil
}

func (p *provisionPhase) Doctor() {
	checkDeps()
}

type provisionState struct {
	ctx        *station.RunContext
	prog       station.Programmer
	existing   station.UICRIdentity
	chipUID    string
	ficrInfo   station.HardwareIDs
	serial     string
	deviceUUID string
}

// buildProvisionTree — fresh device: erase, recover, provision from scratch.
func buildProvisionTree(st *provisionState) *station.TestNode {
	return &station.TestNode{
		ID:   "provision",
		Name: "Device Provisioning",
		Setup: func(nc *station.PhaseCtx) error {
			fmt.Printf("=== Device Provisioning (fresh) ===\n")
			fmt.Printf("  Program: %s\n", station.ProgramVersionString())
			fmt.Printf("  Station: %s\n", station.StationVersionString())
			fmt.Println()

			st.prog = st.ctx.Instruments.Programmer
			if st.prog == nil {
				return fmt.Errorf("no Programmer instrument")
			}
			return nil
		},
		Teardown: func(nc *station.PhaseCtx) {
			if st.chipUID != "" && st.serial != "" {
				fmt.Printf("\n  Provisioning complete: %s → %s\n", st.chipUID, st.serial)
			}
		},
		Children: []*station.TestNode{
			{
				ID:   "recover",
				Name: "Recover APP Core",
				Run: func(nc *station.PhaseCtx) {
					t0 := time.Now()
					fmt.Println("Recovering application core...")
					err := st.prog.Recover("CP_APPLICATION")
					ms := int(time.Since(t0).Milliseconds())
					if err != nil {
						nc.AddResult(station.TestResult{
							TestID: "recover", Verdict: "FAIL",
							Detail: fmt.Sprintf("App core recover failed: %v", err),
						})
						return
					}
					nc.AddResult(station.TestResult{
						TestID: "recover", Verdict: "PASS",
						Measured: ms, UpperLimit: 300000, Comparator: "LE", Units: "ms",
						DurationMs: ms, Detail: "OK",
					})
				},
			},
			{
				ID:   "disable_approtect",
				Name: "Disable APPROTECT",
				Run: func(nc *station.PhaseCtx) {
					for _, addr := range []uint32{0x50004000, 0x50004004} {
						if err := st.prog.WriteMemory(addr, 0x50FA50FA); err != nil {
							nc.AddResult(station.TestResult{
								TestID: "disable_approtect", Verdict: "FAIL",
								Detail: fmt.Sprintf("SECUREAPPROTECT disable at 0x%08X failed: %v", addr, err),
							})
							return
						}
					}
					for _, addr := range []uint32{0x00FF8000, 0x00FF8004} {
						st.prog.WriteMemory(addr, 0x50FA50FA)
					}
					st.prog.Reset()
					time.Sleep(1 * time.Second)
					nc.AddResult(station.TestResult{
						TestID: "disable_approtect", Verdict: "PASS",
						Detail: "APPROTECT + SECUREAPPROTECT disabled",
					})
				},
			},
			nodeReadChipUID(st),
			nodeReadFICRInfo(st),
			nodeProvisionAPI(st),
			nodeWriteSerial(st),
			nodeVerifySerial(st),
			nodeWriteBoardRev(st),
		},
	}
}

// buildReprovisionTree — device already has identity, no erase.
// One UICR read, one validation, then re-provision.
func buildReprovisionTree(st *provisionState) *station.TestNode {
	return &station.TestNode{
		ID:   "reprovision",
		Name: "Device Re-Provisioning",
		Setup: func(nc *station.PhaseCtx) error {
			fmt.Printf("=== Device Re-Provisioning ===\n")
			fmt.Printf("  Program: %s\n", station.ProgramVersionString())
			fmt.Printf("  Station: %s\n", station.StationVersionString())
			fmt.Println()

			st.prog = st.ctx.Instruments.Programmer
			if st.prog == nil {
				return fmt.Errorf("no Programmer instrument")
			}
			return nil
		},
		Teardown: func(nc *station.PhaseCtx) {
			if st.chipUID != "" && st.serial != "" {
				fmt.Printf("\n  Re-provisioning complete: %s → %s\n", st.chipUID, st.serial)
			}
		},
		Children: []*station.TestNode{
			{
				ID:   "read_uicr",
				Name: "Read UICR Identity",
				Run: func(nc *station.PhaseCtx) {
					t0 := time.Now()
					st.existing = station.ReadUICRIdentityViaInstrument(st.prog)
					ms := int(time.Since(t0).Milliseconds())
					detail := fmt.Sprintf("serial=%q board_rev=%q", st.existing.Serial, st.existing.BoardRev)
					if st.existing.Serial != "" {
						fmt.Printf("  Existing: %s (rev %s)\n", st.existing.Serial, st.existing.BoardRev)
					} else {
						fmt.Printf("  Existing: (empty UICR)\n")
					}
					nc.AddResult(station.TestResult{
						TestID: "read_uicr", Verdict: "PASS",
						Measured: ms, UpperLimit: 300000, Comparator: "LE", Units: "ms",
						DurationMs: ms, Detail: detail,
					})
				},
			},
			{
				ID:   "validate_uicr",
				Name: "Validate UICR Identity",
				Run: func(nc *station.PhaseCtx) {
					if st.existing.Serial == "" {
						nc.AddResult(station.TestResult{
							TestID: "validate_uicr", Verdict: "FAIL",
							Detail: "device has no serial — use fresh provision instead",
						})
						return
					}
					if station.BoardRev != "" && st.existing.BoardRev != "" && st.existing.BoardRev != station.BoardRev {
						nc.AddResult(station.TestResult{
							TestID: "validate_uicr", Verdict: "FAIL",
							Measured: st.existing.BoardRev, LowerLimit: station.BoardRev, UpperLimit: station.BoardRev,
							Comparator: "EQ", Units: "rev",
							Detail: fmt.Sprintf("device rev %q does not match expected %q", st.existing.BoardRev, station.BoardRev),
						})
						return
					}
					nc.AddResult(station.TestResult{
						TestID: "validate_uicr", Verdict: "PASS",
						Detail: fmt.Sprintf("serial=%s rev=%s", st.existing.Serial, st.existing.BoardRev),
					})
				},
			},
			nodeReadChipUID(st),
			nodeReadFICRInfo(st),
			nodeProvisionAPI(st),
			nodeWriteSerial(st),
			nodeVerifySerial(st),
			nodeWriteBoardRev(st),
		},
	}
}

// Shared nodes used by both provision and re-provision trees.

func nodeReadChipUID(st *provisionState) *station.TestNode {
	return &station.TestNode{
		ID:   "read_chip_uid",
		Name: "Read Chip UID",
		Run: func(nc *station.PhaseCtx) {
			t0 := time.Now()
			st.chipUID = station.ReadChipUIDViaInstrument(st.prog)
			ms := int(time.Since(t0).Milliseconds())
			if st.chipUID == "" {
				nc.AddResult(station.TestResult{
					TestID: "read_chip_uid", Verdict: "FAIL",
					Detail: "Cannot read FICR.INFO.DEVICEID",
				})
				return
			}
			nc.AddResult(station.TestResult{
				TestID: "read_chip_uid", Verdict: "PASS",
				Measured: ms, UpperLimit: 300000, Comparator: "LE", Units: "ms",
				DurationMs: ms, Detail: st.chipUID,
			})
			nc.Meta["chip_uid"] = st.chipUID
			nc.Meta["device_id"] = st.chipUID
		},
	}
}

func nodeReadFICRInfo(st *provisionState) *station.TestNode {
	return &station.TestNode{
		ID:   "read_ficr_info",
		Name: "Read FICR Info",
		Run: func(nc *station.PhaseCtx) {
			t0 := time.Now()
			st.ficrInfo = station.ReadFICRInfoViaInstrument(st.prog)
			if st.existing.Serial != "" {
				st.ficrInfo.Serial = st.existing.Serial
			}
			ficrFields := 0
			for _, v := range []string{st.ficrInfo.ChipFamily, st.ficrInfo.ChipVariant, st.ficrInfo.ChipPackage, st.ficrInfo.BTAddr, st.ficrInfo.ChipUID} {
				if v != "" {
					ficrFields++
				}
			}
			ms := int(time.Since(t0).Milliseconds())
			nc.AddResult(station.TestResult{
				TestID: "read_ficr_info", Verdict: "PASS",
				Measured: ms, UpperLimit: 300000, Comparator: "LE", Units: "ms",
				DurationMs: ms, Detail: fmt.Sprintf("%d fields", ficrFields),
			})
			fmt.Printf("  Chip UID:  %s\n", st.chipUID)
			if st.existing.Serial != "" {
				fmt.Printf("  Previous:  %s (re-provisioning)\n", st.existing.Serial)
			} else {
				fmt.Printf("  Status:    new device\n")
			}
		},
	}
}

func nodeProvisionAPI(st *provisionState) *station.TestNode {
	return &station.TestNode{
		ID:   "provision_api",
		Name: "Provision API",
		Run: func(nc *station.PhaseCtx) {
			t0 := time.Now()
			client := station.Platform()
			if client == nil {
				nc.AddResult(station.TestResult{
					TestID: "provision_api", Verdict: "FAIL",
					Detail: "No platform client — ANF_TOKEN not set",
				})
				return
			}

			stationUUID := station.ANFStationUUID
			if stationUUID == "" {
				stationUUID = station.StationID
			}

			hwIDs := map[string]string{"chip_uid": st.chipUID}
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
			} else if st.existing.BoardRev != "" {
				hwIDs["board_rev"] = st.existing.BoardRev
			}

			params := anf.ProvisionParams{
				ProductID:    station.ANFProductID,
				PersistentID: st.chipUID,
				RevisionID:   station.ANFRevisionID,
				ProgramID:    station.ANFProgramID,
				HardwareIDs:  hwIDs,
			}

			provResult, err := client.StationProvision(context.Background(), stationUUID, params)
			ms := int(time.Since(t0).Milliseconds())
			if err != nil {
				nc.AddResult(station.TestResult{
					TestID: "provision_api", Verdict: "FAIL",
					Measured: ms, UpperLimit: 300000, Comparator: "LE", Units: "ms",
					DurationMs: ms, Detail: fmt.Sprintf("API call failed: %v", err),
				})
				return
			}

			st.serial = provResult.Serial
			if st.serial == "" && provResult.Device != nil {
				st.serial = provResult.Device.Serial
			}
			if st.serial == "" {
				nc.AddResult(station.TestResult{
					TestID: "provision_api", Verdict: "FAIL",
					Detail: "API returned empty serial",
				})
				return
			}

			if provResult.Device != nil {
				st.deviceUUID = provResult.Device.ID
			}

			nc.AddResult(station.TestResult{
				TestID: "provision_api", Verdict: "PASS",
				Measured: ms, UpperLimit: 300000, Comparator: "LE", Units: "ms",
				DurationMs: ms, Detail: fmt.Sprintf("serial=%s", st.serial),
			})

			nc.Meta["provision_serial"] = st.serial
			nc.Meta["device_uuid"] = st.deviceUUID
			if provResult.ActivationCode != "" {
				nc.Meta["activation_code"] = provResult.ActivationCode
			}
			if provResult.Device != nil && provResult.Device.TrackingCode != "" {
				nc.Meta["tracking_code"] = provResult.Device.TrackingCode
			}
			if nc.Meta["tracking_code"] == "" && st.deviceUUID != "" {
				if dev, err := client.GetDevice(context.Background(), st.deviceUUID); err == nil && dev.TrackingCode != "" {
					nc.Meta["tracking_code"] = dev.TrackingCode
				}
			}

			fmt.Printf("  Serial:    %s\n", st.serial)
			fmt.Printf("  Device:    %s\n", st.deviceUUID)
			if tc := nc.Meta["tracking_code"]; tc != "" {
				fmt.Printf("  Tracking:  %s\n", tc)
			}
		},
	}
}

func nodeWriteSerial(st *provisionState) *station.TestNode {
	return &station.TestNode{
		ID:   "write_serial",
		Name: "Write Serial",
		Run: func(nc *station.PhaseCtx) {
			t0 := time.Now()
			if err := station.WriteUICRSerialViaInstrument(st.prog, st.serial); err != nil {
				ms := int(time.Since(t0).Milliseconds())
				nc.AddResult(station.TestResult{
					TestID: "write_serial", Verdict: "FAIL",
					Measured: ms, UpperLimit: 300000, Comparator: "LE", Units: "ms",
					DurationMs: ms, Detail: fmt.Sprintf("UICR write failed: %v", err),
				})
				return
			}
			ms := int(time.Since(t0).Milliseconds())
			nc.AddResult(station.TestResult{
				TestID: "write_serial", Verdict: "PASS",
				Measured: ms, UpperLimit: 300000, Comparator: "LE", Units: "ms",
				DurationMs: ms, Detail: fmt.Sprintf("%s -> UICR.CUSTOMER", st.serial),
			})
		},
	}
}

func nodeVerifySerial(st *provisionState) *station.TestNode {
	return &station.TestNode{
		ID:   "verify_serial",
		Name: "Verify Serial",
		Run: func(nc *station.PhaseCtx) {
			t0 := time.Now()
			readback := station.ReadUICRSerialViaInstrument(st.prog)
			ms := int(time.Since(t0).Milliseconds())
			if readback != st.serial {
				nc.AddResult(station.TestResult{
					TestID: "verify_serial", Verdict: "FAIL",
					Measured: readback, LowerLimit: st.serial, UpperLimit: st.serial,
					Comparator: "EQ", Units: "serial", DurationMs: ms,
					Detail: fmt.Sprintf("readback mismatch: got %q, expected %q", readback, st.serial),
				})
				return
			}
			nc.AddResult(station.TestResult{
				TestID: "verify_serial", Verdict: "PASS",
				Measured: readback, LowerLimit: st.serial, UpperLimit: st.serial,
				Comparator: "EQ", Units: "serial", DurationMs: ms,
				Detail: fmt.Sprintf("readback=%s", readback),
			})
		},
	}
}

func nodeWriteBoardRev(st *provisionState) *station.TestNode {
	return &station.TestNode{
		ID:   "write_board_rev",
		Name: "Write Board Rev",
		Run: func(nc *station.PhaseCtx) {
			if station.BoardRev == "" {
				if st.existing.BoardRev != "" {
					nc.Meta["board_rev"] = st.existing.BoardRev
					fmt.Printf("  Board Rev: %s (from UICR)\n", st.existing.BoardRev)
				}
				nc.AddResult(station.TestResult{
					TestID: "write_board_rev", Verdict: "SKIP",
					Detail: "board rev not configured", Optional: true,
				})
				return
			}

			t0 := time.Now()
			if err := station.WriteUICRBoardRevViaInstrument(st.prog, station.BoardRev); err != nil {
				ms := int(time.Since(t0).Milliseconds())
				nc.AddResult(station.TestResult{
					TestID: "write_board_rev", Verdict: "FAIL",
					Measured: ms, UpperLimit: 300000, Comparator: "LE", Units: "ms",
					DurationMs: ms, Detail: fmt.Sprintf("UICR board rev write failed: %v", err),
				})
				return
			}
			ms := int(time.Since(t0).Milliseconds())

			revReadback := station.ReadUICRBoardRevViaInstrument(st.prog)
			if revReadback != station.BoardRev {
				nc.AddResult(station.TestResult{
					TestID: "write_board_rev", Verdict: "FAIL",
					Measured: revReadback, LowerLimit: station.BoardRev, UpperLimit: station.BoardRev,
					Comparator: "EQ", Units: "rev", DurationMs: ms,
					Detail: fmt.Sprintf("readback mismatch: got %q, expected %q", revReadback, station.BoardRev),
				})
				return
			}
			nc.AddResult(station.TestResult{
				TestID: "write_board_rev", Verdict: "PASS",
				Measured: revReadback, LowerLimit: station.BoardRev, UpperLimit: station.BoardRev,
				Comparator: "EQ", Units: "rev", DurationMs: ms,
				Detail: fmt.Sprintf("%s -> UICR.CUSTOMER+32", station.BoardRev),
			})
			nc.Meta["board_rev"] = station.BoardRev
			fmt.Printf("  Board Rev: %s\n", station.BoardRev)
		},
	}
}

func checkDeps() {
	station.CheckNrfjprogDoctor()
	station.CheckPython()
	station.CheckJLink()
}
