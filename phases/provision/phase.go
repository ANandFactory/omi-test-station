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

	testResults, meta, err := runProvision(ctx)
	result.Meta = meta
	result.Results = append(result.Results, testResults...)
	if err != nil {
		return result, err
	}

	if chipUID := meta["chip_uid"]; chipUID != "" {
		if serial := meta["provision_serial"]; serial != "" {
			station.SaveCachedDevice(station.CachedDevice{
				ChipUID:    chipUID,
				Serial:     serial,
				DeviceUUID: meta["device_uuid"],
				CachedAt:   time.Now().UTC().Format(time.RFC3339),
			})
		}
	}

	return result, nil
}

func (p *provisionPhase) Doctor() {
	checkDeps()
}

func runProvision(ctx *station.RunContext) ([]station.TestResult, map[string]string, error) {
	fmt.Printf("=== Device Provisioning ===\n")
	fmt.Printf("  Program: %s\n", station.ProgramVersionString())
	fmt.Printf("  Station: %s\n", station.StationVersionString())
	fmt.Println()

	jlink := ctx.JLink
	if jlink == "" {
		jlink, _ = station.DetectJLink()
	}
	if jlink == "" {
		return nil, nil, fmt.Errorf("no J-Link probe detected")
	}

	var results []station.TestResult
	meta := map[string]string{}

	// Step 1: Check existing state (before recover wipes UICR)
	existingSerial := station.ReadUICRSerial(jlink)
	existingBoardRev := station.ReadUICRBoardRev(jlink)

	// Step 1b: Validate board revision (re-provision safety check)
	if station.BoardRev != "" {
		if existingBoardRev != "" && existingBoardRev != station.BoardRev {
			results = append(results, station.TestResult{
				TestID: "validate_board_rev", Verdict: "FAIL", Group: "Tests",
				Measured: existingBoardRev, LowerLimit: station.BoardRev, UpperLimit: station.BoardRev,
				Comparator: "EQ", Units: "rev",
				Detail: fmt.Sprintf("device has rev %q but binary expects %q", existingBoardRev, station.BoardRev),
			})
			return results, meta, fmt.Errorf("board rev mismatch: device %q != expected %q", existingBoardRev, station.BoardRev)
		}
		if existingBoardRev != "" {
			results = append(results, station.TestResult{
				TestID: "validate_board_rev", Verdict: "PASS", Group: "Tests",
				Measured: existingBoardRev, LowerLimit: station.BoardRev, UpperLimit: station.BoardRev,
				Comparator: "EQ", Units: "rev",
				Detail: fmt.Sprintf("device rev %s matches expected", existingBoardRev),
			})
		}
	}

	// Step 1b: Validate board revision (re-provision safety check)
	if station.BoardRev != "" {
		existingRev := station.ReadUICRBoardRev(jlink)
		if existingRev != "" && existingRev != station.BoardRev {
			results = append(results, station.TestResult{
				TestID: "validate_board_rev", Verdict: "FAIL", Group: "Tests",
				Measured: existingRev, LowerLimit: station.BoardRev, UpperLimit: station.BoardRev,
				Comparator: "EQ", Units: "rev",
				Detail: fmt.Sprintf("device has rev %q but binary expects %q", existingRev, station.BoardRev),
			})
			return results, meta, fmt.Errorf("board rev mismatch: device %q != expected %q", existingRev, station.BoardRev)
		}
		if existingRev != "" {
			results = append(results, station.TestResult{
				TestID: "validate_board_rev", Verdict: "PASS", Group: "Tests",
				Measured: existingRev, LowerLimit: station.BoardRev, UpperLimit: station.BoardRev,
				Comparator: "EQ", Units: "rev",
				Detail: fmt.Sprintf("device rev %s matches expected", existingRev),
			})
		}
	}

	// Step 2: Recover APP core (ERASEALL wipes flash+UICR for BOTH cores on nRF5340)
	// Do NOT recover NET core separately — it re-triggers ERASEALL which re-enables APPROTECT
	t0 := time.Now()
	fmt.Println("Recovering application core...")
	out, err := station.RunNrfjprog("--recover", "--coprocessor", "CP_APPLICATION", "-f", "NRF53", "--snr", jlink)
	station.KillJLink()
	if err != nil {
		results = append(results, station.TestResult{
			TestID: "recover", Verdict: "FAIL", Group: "Tests",
			Detail: fmt.Sprintf("App core recover failed: %s", strings.TrimSpace(out)),
		})
		return results, meta, fmt.Errorf("app core recover: %w", err)
	}
	time.Sleep(2 * time.Second)
	recoverMs := int(time.Since(t0).Milliseconds())

	results = append(results, station.TestResult{
		TestID: "recover", Verdict: "PASS", Group: "Tests",
		Measured: recoverMs, UpperLimit: 300000, Comparator: "LE", Units: "ms",
		DurationMs: recoverMs,
		Detail:     fmt.Sprintf("OK"),
	})

	// Step 3: Disable SECUREAPPROTECT (CTRL-AP volatile registers)
	if err := station.DisableSecureAPProtect(jlink); err != nil {
		results = append(results, station.TestResult{
			TestID: "recover", Verdict: "FAIL", Group: "Tests",
			Detail: fmt.Sprintf("SECUREAPPROTECT disable failed: %v", err),
		})
		return results, meta, fmt.Errorf("SECUREAPPROTECT disable: %w", err)
	}

	// Step 4: Disable APPROTECT in UICR (persistent storage)
	station.RunNrfjprog("--memwr", "0x00FF8000", "--val", "0x50FA50FA", "-f", "NRF53", "--snr", jlink)
	station.KillJLink()
	time.Sleep(500 * time.Millisecond)
	station.RunNrfjprog("--memwr", "0x00FF8004", "--val", "0x50FA50FA", "-f", "NRF53", "--snr", jlink)
	station.KillJLink()
	time.Sleep(500 * time.Millisecond)
	station.RunNrfjprog("--reset", "-f", "NRF53", "--snr", jlink)
	station.KillJLink()
	time.Sleep(3 * time.Second)

	// Step 4: Read chip UID from FICR
	t2 := time.Now()
	chipUID := station.ReadChipUID(jlink)
	uidMs := int(time.Since(t2).Milliseconds())
	if chipUID == "" {
		results = append(results, station.TestResult{
			TestID: "read_chip_uid", Verdict: "FAIL", Group: "Tests",
			Detail: "Cannot read FICR.INFO.DEVICEID",
		})
		return results, meta, fmt.Errorf("cannot read chip UID")
	}
	results = append(results, station.TestResult{
		TestID: "read_chip_uid", Verdict: "PASS", Group: "Tests",
		Measured: uidMs, UpperLimit: 300000, Comparator: "LE", Units: "ms",
		DurationMs: uidMs,
		Detail:     chipUID,
	})
	meta["chip_uid"] = chipUID
	meta["device_id"] = chipUID

	// Step 5: Read FICR hardware info
	t2b := time.Now()
	ficrInfo := station.ReadFICRInfo(jlink)
	ficrInfo.ChipUID = chipUID
	if existingSerial != "" {
		ficrInfo.Serial = existingSerial
	}
	ficrFields := 0
	if ficrInfo.FICRPart != "" {
		ficrFields++
	}
	if ficrInfo.FICRVariant != "" {
		ficrFields++
	}
	if ficrInfo.FICRPackage != "" {
		ficrFields++
	}
	if ficrInfo.BTAddr != "" {
		ficrFields++
	}
	if ficrInfo.ChipUID != "" {
		ficrFields++
	}
	ficrMs := int(time.Since(t2b).Milliseconds())
	results = append(results, station.TestResult{
		TestID: "read_ficr_info", Verdict: "PASS", Group: "Tests",
		Measured: ficrMs, UpperLimit: 300000, Comparator: "LE", Units: "ms",
		DurationMs: ficrMs,
		Detail:     fmt.Sprintf("%d fields", ficrFields),
	})

	fmt.Printf("  Chip UID:  %s\n", chipUID)
	if existingSerial != "" {
		fmt.Printf("  Previous:  %s (re-provisioning)\n", existingSerial)
	} else {
		fmt.Printf("  Status:    new device\n")
	}

	// Step 6: Call platform API to mint serial
	t3 := time.Now()
	client := station.Platform()
	if client == nil {
		results = append(results, station.TestResult{
			TestID: "provision_api", Verdict: "FAIL", Group: "Tests",
			Detail: "No platform client — ANF_TOKEN not set",
		})
		return results, meta, fmt.Errorf("platform client not configured (ANF_TOKEN required)")
	}

	stationUUID := station.ANFStationUUID
	if stationUUID == "" {
		stationUUID = station.StationID
	}

	hwIDs := map[string]string{
		"chip_uid": chipUID,
	}
	if ficrInfo.FICRPart != "" {
		hwIDs["ficr_part"] = ficrInfo.FICRPart
	}
	if ficrInfo.FICRVariant != "" {
		hwIDs["ficr_variant"] = ficrInfo.FICRVariant
	}
	if ficrInfo.FICRPackage != "" {
		hwIDs["ficr_package"] = ficrInfo.FICRPackage
	}
	if ficrInfo.BTAddr != "" {
		hwIDs["bt_addr"] = ficrInfo.BTAddr
	}
	if station.BoardRev != "" {
		hwIDs["board_rev"] = station.BoardRev
	} else if existingBoardRev != "" {
		hwIDs["board_rev"] = existingBoardRev
	}

	params := anf.ProvisionParams{
		ProductID:    station.ANFProductID,
		PersistentID: chipUID,
		RevisionID:   station.ANFRevisionID,
		ProgramID:    station.ProgramIDForPhase("provision"),
		HardwareIDs:  hwIDs,
	}

	provResult, err := client.StationProvision(context.Background(), stationUUID, params)
	apiMs := int(time.Since(t3).Milliseconds())
	if err != nil {
		results = append(results, station.TestResult{
			TestID: "provision_api", Verdict: "FAIL", Group: "Tests",
			Measured: apiMs, UpperLimit: 300000, Comparator: "LE", Units: "ms",
			DurationMs: apiMs, Detail: fmt.Sprintf("API call failed: %v", err),
		})
		return results, meta, fmt.Errorf("provision API: %w", err)
	}

	serial := provResult.Serial
	if serial == "" && provResult.Device != nil {
		serial = provResult.Device.Serial
	}
	if serial == "" {
		results = append(results, station.TestResult{
			TestID: "provision_api", Verdict: "FAIL", Group: "Tests",
			Detail: "API returned empty serial",
		})
		return results, meta, fmt.Errorf("provision API returned empty serial")
	}

	deviceUUID := ""
	if provResult.Device != nil {
		deviceUUID = provResult.Device.ID
	}

	results = append(results, station.TestResult{
		TestID: "provision_api", Verdict: "PASS", Group: "Tests",
		Measured: apiMs, UpperLimit: 300000, Comparator: "LE", Units: "ms",
		DurationMs: apiMs,
		Detail:     fmt.Sprintf("serial=%s", serial),
	})

	meta["provision_serial"] = serial
	meta["device_uuid"] = deviceUUID
	if provResult.ActivationCode != "" {
		meta["activation_code"] = provResult.ActivationCode
	}

	fmt.Printf("  Serial:    %s\n", serial)
	fmt.Printf("  Device:    %s\n", deviceUUID)

	// Step 7: Write serial to UICR
	t4 := time.Now()
	if err := station.WriteUICRSerial(jlink, serial); err != nil {
		writeMs := int(time.Since(t4).Milliseconds())
		results = append(results, station.TestResult{
			TestID: "write_serial", Verdict: "FAIL", Group: "Tests",
			Measured: writeMs, UpperLimit: 300000, Comparator: "LE", Units: "ms",
			DurationMs: writeMs, Detail: fmt.Sprintf("UICR write failed: %v", err),
		})
		return results, meta, fmt.Errorf("UICR write: %w", err)
	}
	writeMs := int(time.Since(t4).Milliseconds())
	results = append(results, station.TestResult{
		TestID: "write_serial", Verdict: "PASS", Group: "Tests",
		Measured: writeMs, UpperLimit: 300000, Comparator: "LE", Units: "ms",
		DurationMs: writeMs,
		Detail:     fmt.Sprintf("%s -> UICR.CUSTOMER", serial),
	})

	// Step 8: Verify readback (WriteUICRSerial already does internal verify;
	// this is a separate J-Link session readback for the test record)
	time.Sleep(2 * time.Second)
	t5 := time.Now()
	readback := station.ReadUICRSerial(jlink)
	verifyMs := int(time.Since(t5).Milliseconds())
	if readback != serial {
		results = append(results, station.TestResult{
			TestID: "verify_serial", Verdict: "FAIL", Group: "Tests",
			Measured: readback, LowerLimit: serial, UpperLimit: serial,
			Comparator: "EQ", Units: "serial", DurationMs: verifyMs,
			Detail: fmt.Sprintf("readback mismatch: got %q, expected %q", readback, serial),
		})
		return results, meta, fmt.Errorf("UICR verify: got %q, expected %q", readback, serial)
	}
	results = append(results, station.TestResult{
		TestID: "verify_serial", Verdict: "PASS", Group: "Tests",
		Measured: readback, LowerLimit: serial, UpperLimit: serial,
		Comparator: "EQ", Units: "serial", DurationMs: verifyMs,
		Detail: fmt.Sprintf("readback=%s, expected=%s", readback, serial),
	})

	// Step 9: Write board revision to UICR (offset 32)
	if station.BoardRev != "" {
		t6 := time.Now()
		if err := station.WriteUICRBoardRev(jlink, station.BoardRev); err != nil {
			revMs := int(time.Since(t6).Milliseconds())
			results = append(results, station.TestResult{
				TestID: "write_board_rev", Verdict: "FAIL", Group: "Tests",
				Measured: revMs, UpperLimit: 300000, Comparator: "LE", Units: "ms",
				DurationMs: revMs, Detail: fmt.Sprintf("UICR board rev write failed: %v", err),
			})
			return results, meta, fmt.Errorf("UICR board rev write: %w", err)
		}
		revMs := int(time.Since(t6).Milliseconds())

		revReadback := station.ReadUICRBoardRev(jlink)
		if revReadback != station.BoardRev {
			results = append(results, station.TestResult{
				TestID: "write_board_rev", Verdict: "FAIL", Group: "Tests",
				Measured: revReadback, LowerLimit: station.BoardRev, UpperLimit: station.BoardRev,
				Comparator: "EQ", Units: "rev", DurationMs: revMs,
				Detail: fmt.Sprintf("board rev readback mismatch: got %q, expected %q", revReadback, station.BoardRev),
			})
			return results, meta, fmt.Errorf("UICR board rev verify: got %q, expected %q", revReadback, station.BoardRev)
		}
		results = append(results, station.TestResult{
			TestID: "write_board_rev", Verdict: "PASS", Group: "Tests",
			Measured: revReadback, LowerLimit: station.BoardRev, UpperLimit: station.BoardRev,
			Comparator: "EQ", Units: "rev", DurationMs: revMs,
			Detail: fmt.Sprintf("%s -> UICR.CUSTOMER+32", station.BoardRev),
		})
		meta["board_rev"] = station.BoardRev
		fmt.Printf("  Board Rev: %s\n", station.BoardRev)
	} else if existingBoardRev != "" {
		meta["board_rev"] = existingBoardRev
		fmt.Printf("  Board Rev: %s (from UICR)\n", existingBoardRev)
	}

	fmt.Printf("\n  Provisioning complete: %s → %s\n", chipUID, serial)

	return results, meta, nil
}

func checkDeps() {
	_, err := exec.Command("which", "nrfjprog").CombinedOutput()
	if err != nil {
		fmt.Println("  [WARN] nrfjprog not found (required for device provisioning)")
	} else {
		fmt.Println("  [OK] nrfjprog")
	}
}
