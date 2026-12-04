package nrf

import (
	"fmt"
	"time"

	station "anf-station-sdk/station"
)

// ReProvision recovers a device and restores its UICR serial cache.
// Used by the pipeline when a previous phase enabled APPROTECT
// and the next phase needs debug access + UICR intact.
func ReProvision(jlink, serial string) ([]station.TestResult, error) {
	var results []station.TestResult
	t0 := time.Now()

	fmt.Println("\n=== Re-Provision (UICR Restore) ===")
	fmt.Printf("  J-Link:  %s\n", jlink)
	fmt.Printf("  Serial:  %s\n", serial)
	fmt.Println()

	// Step 1: Recover APP core — ERASEALL wipes flash+UICR for BOTH cores on nRF5340
	fmt.Println("Recovering device (unlocking APPROTECT)...")
	out, err := RunNrfutil("device", "recover", "--serial-number", jlink, "--core", "Application", "--family", "nrf53")
	if err != nil {
		results = append(results, station.TestResult{
			TestID: "reprovision_recover", Verdict: "FAIL",
			Detail: fmt.Sprintf("recover APP: %s", out),
		})
		return results, fmt.Errorf("re-provision recover: %w", err)
	}
	KillJLink()
	time.Sleep(2 * time.Second)
	if err := DisableSecureAPProtect(jlink); err != nil {
		results = append(results, station.TestResult{
			TestID: "reprovision_recover", Verdict: "FAIL",
			Detail: fmt.Sprintf("SECUREAPPROTECT disable: %v", err),
		})
		return results, fmt.Errorf("re-provision SECUREAPPROTECT: %w", err)
	}
	recoverMs := int(time.Since(t0).Milliseconds())
	results = append(results, station.SetupMeasured("reprovision_recover", "PASS",
		recoverMs, 0, 30000, "ms", "APP core recovered — SECUREAPPROTECT disabled", recoverMs))

	// Step 2: Verify FICR chip_uid is still readable
	chipUID := ReadChipUID(jlink)
	if chipUID == "" {
		results = append(results, station.TestResult{
			TestID: "reprovision_ficr", Verdict: "FAIL",
			Detail: "Cannot read FICR chip_uid after recovery",
		})
		return results, fmt.Errorf("re-provision: cannot read FICR after recovery")
	}
	results = append(results, station.TestResult{
		TestID: "reprovision_ficr", Verdict: "PASS", Measured: chipUID, Units: "hex",
		Detail: fmt.Sprintf("FICR.DEVICEID: %s", chipUID),
	})

	// Step 3: Write serial to UICR cache
	fmt.Printf("Writing UICR serial: %s\n", serial)
	if err := WriteUICRSerial(jlink, serial); err != nil {
		results = append(results, station.TestResult{
			TestID: "reprovision_uicr_write", Verdict: "FAIL", Detail: err.Error(),
		})
		return results, fmt.Errorf("re-provision write UICR: %w", err)
	}
	results = append(results, station.TestResult{
		TestID: "reprovision_uicr_write", Verdict: "PASS", Measured: serial, Units: "serial",
		Detail: "UICR serial cache restored",
	})

	// Step 4: Verify readback
	readback := ReadUICRSerial(jlink)
	if readback != serial {
		results = append(results, station.TestResult{
			TestID: "reprovision_uicr_verify", Verdict: "FAIL",
			Measured: readback, LowerLimit: serial, UpperLimit: serial,
			Comparator: "EQ", Units: "serial",
			Detail: fmt.Sprintf("readback mismatch: got %q, expected %q", readback, serial),
		})
		return results, fmt.Errorf("re-provision UICR verify: got %q, expected %q", readback, serial)
	}
	results = append(results, station.TestResult{
		TestID: "reprovision_uicr_verify", Verdict: "PASS",
		Measured: readback, LowerLimit: serial, UpperLimit: serial,
		Comparator: "EQ", Units: "serial",
		Detail: "UICR readback matches — device identity restored",
	})

	// Step 5: Restore board rev if binary has one baked in
	if station.BoardRev != "" {
		fmt.Printf("Writing UICR board rev: %s\n", station.BoardRev)
		if err := WriteUICRBoardRev(jlink, station.BoardRev); err != nil {
			results = append(results, station.TestResult{
				TestID: "reprovision_board_rev", Verdict: "FAIL", Detail: err.Error(),
			})
			return results, fmt.Errorf("re-provision write board rev: %w", err)
		}
		results = append(results, station.TestResult{
			TestID: "reprovision_board_rev", Verdict: "PASS",
			Measured: station.BoardRev, Units: "rev",
			Detail: "UICR board revision restored",
		})
	}

	totalMs := int(time.Since(t0).Milliseconds())
	fmt.Printf("  Re-provision complete (%dms)\n\n", totalMs)

	KillJLink()
	return results, nil
}

// VerifyUICRGate reads the UICR serial and returns a FAIL result if empty.
// Used as an end-of-phase shipping gate.
func VerifyUICRGate(jlink, expectedSerial string) station.TestResult {
	t0 := time.Now()
	actual := ReadUICRSerial(jlink)
	ms := int(time.Since(t0).Milliseconds())
	KillJLink()

	if actual == "" {
		return station.TestResult{
			TestID: "uicr_gate", Verdict: "FAIL",
			Measured: "empty", LowerLimit: expectedSerial, UpperLimit: expectedSerial,
			Comparator: "EQ", Units: "serial", DurationMs: ms,
			Detail: "UICR serial empty — device cannot ship without identity",
		}
	}
	if expectedSerial != "" && actual != expectedSerial {
		return station.TestResult{
			TestID: "uicr_gate", Verdict: "FAIL",
			Measured: actual, LowerLimit: expectedSerial, UpperLimit: expectedSerial,
			Comparator: "EQ", Units: "serial", DurationMs: ms,
			Detail: fmt.Sprintf("UICR serial mismatch: got %q, expected %q", actual, expectedSerial),
		}
	}
	return station.TestResult{
		TestID: "uicr_gate", Verdict: "PASS",
		Measured: actual, LowerLimit: expectedSerial, UpperLimit: expectedSerial,
		Comparator: "EQ", Units: "serial", DurationMs: ms,
		Detail: "UICR serial present — device identity intact",
	}
}
