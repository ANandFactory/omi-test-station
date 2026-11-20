package provision

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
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
		RequiresEraseAll: true,
	}
}

func (p *provisionPhase) Run(ctx *station.RunContext) (*station.PhaseResult, error) {
	info := p.Info()
	result := &station.PhaseResult{
		Meta:       map[string]string{},
		GroupOrder: []string{"Tests"},
	}

	ctx.DetectJLinkIfNeeded()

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

func (p *provisionPhase) Doctor() {
	checkDeps()
}

type provisionState struct {
	ctx              *station.RunContext
	jlink            string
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

			st.jlink = st.ctx.JLink
			if st.jlink == "" {
				st.jlink, _ = station.DetectJLink()
			}
			if st.jlink == "" {
				return fmt.Errorf("no J-Link probe detected")
			}

			st.existingSerial = station.ReadUICRSerial(st.jlink)
			st.existingBoardRev = station.ReadUICRBoardRev(st.jlink)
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
					out, err := station.RunNrfjprog("--recover", "--coprocessor", "CP_APPLICATION", "-f", "NRF53", "--snr", st.jlink)
					station.KillJLink()
					if err != nil {
						nc.AddResult(station.TestResult{
							TestID: "recover", Verdict: "FAIL", Group: "Tests",
							Detail: fmt.Sprintf("App core recover failed: %s", strings.TrimSpace(out)),
						})
						return
					}
					time.Sleep(2 * time.Second)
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
			{
				ID:   "disable_approtect",
				Name: "Disable APPROTECT",
				Run: func(nc *station.NodeCtx) {
					if err := station.DisableSecureAPProtect(st.jlink); err != nil {
						nc.AddResult(station.TestResult{
							TestID: "disable_approtect", Verdict: "FAIL", Group: "Tests",
							Detail: fmt.Sprintf("SECUREAPPROTECT disable failed: %v", err),
						})
						return
					}

					station.RunNrfjprog("--memwr", "0x00FF8000", "--val", "0x50FA50FA", "-f", "NRF53", "--snr", st.jlink)
					station.KillJLink()
					time.Sleep(500 * time.Millisecond)
					station.RunNrfjprog("--memwr", "0x00FF8004", "--val", "0x50FA50FA", "-f", "NRF53", "--snr", st.jlink)
					station.KillJLink()
					time.Sleep(500 * time.Millisecond)
					station.RunNrfjprog("--reset", "-f", "NRF53", "--snr", st.jlink)
					station.KillJLink()
					time.Sleep(3 * time.Second)
				},
			},

			// Step 4: Read chip UID from FICR
			{
				ID:   "read_chip_uid",
				Name: "Read Chip UID",
				Run: func(nc *station.NodeCtx) {
					t0 := time.Now()
					st.chipUID = station.ReadChipUID(st.jlink)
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
					st.ficrInfo = station.ReadFICRInfo(st.jlink)
					st.ficrInfo.ChipUID = st.chipUID
					if st.existingSerial != "" {
						st.ficrInfo.Serial = st.existingSerial
					}
					ficrFields := 0
					if st.ficrInfo.FICRPart != "" {
						ficrFields++
					}
					if st.ficrInfo.FICRVariant != "" {
						ficrFields++
					}
					if st.ficrInfo.FICRPackage != "" {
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
					if st.ficrInfo.FICRPart != "" {
						hwIDs["ficr_part"] = st.ficrInfo.FICRPart
					}
					if st.ficrInfo.FICRVariant != "" {
						hwIDs["ficr_variant"] = st.ficrInfo.FICRVariant
					}
					if st.ficrInfo.FICRPackage != "" {
						hwIDs["ficr_package"] = st.ficrInfo.FICRPackage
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
						ProgramID:    station.ProgramIDForPhase("provision"),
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
					if err := station.WriteUICRSerial(st.jlink, st.serial); err != nil {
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
					time.Sleep(2 * time.Second)
					t0 := time.Now()
					readback := station.ReadUICRSerial(st.jlink)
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
					if err := station.WriteUICRBoardRev(st.jlink, station.BoardRev); err != nil {
						revMs := int(time.Since(t0).Milliseconds())
						nc.AddResult(station.TestResult{
							TestID: "write_board_rev", Verdict: "FAIL", Group: "Tests",
							Measured: revMs, UpperLimit: 300000, Comparator: "LE", Units: "ms",
							DurationMs: revMs, Detail: fmt.Sprintf("UICR board rev write failed: %v", err),
						})
						return
					}
					revMs := int(time.Since(t0).Milliseconds())

					revReadback := station.ReadUICRBoardRev(st.jlink)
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
	_, err := exec.Command("which", "nrfjprog").CombinedOutput()
	if err != nil {
		fmt.Println("  [WARN] nrfjprog not found (required for device provisioning)")
	} else {
		fmt.Println("  [OK] nrfjprog")
	}
}
