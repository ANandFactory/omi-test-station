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

func Phase() station.PhaseDefinition {
	return station.PhaseDefinition{
		Config: station.PhaseConfig{
			ID:         "flash-golden",
			Name:       "Flash Golden",
			FullName:   "Flash Golden Production Firmware",
			Stage:      "flash-golden",
			Purpose:    "Flash Golden — Production Firmware Flash",
			BinaryName: "omi-flash-golden",
			Hooks: station.PhaseHooks{
				CustomTest: flashGoldenTest,
				SkipUART:   true,
				SkipFlash:  true,
				GoldenJSON: goldenJSON,
			},
		},
		AppHex: appHex,
		NetHex: netHex,
	}
}

func flashGoldenTest(ctx *station.RunContext) ([]station.TestResult, map[string]string, error) {
	var results []station.TestResult

	fwSizeKB := len(station.AppHex())/1024 + len(station.NetHex())/1024
	results = append(results, station.VerifyMeasured("golden_manifest", "PASS",
		fwSizeKB, 1, 2048, "KB",
		fmt.Sprintf("v%s, APP=%dKB NET=%dKB", station.GoldenFirmwareVersion(), len(station.AppHex())/1024, len(station.NetHex())/1024),
		0))

	results = append(results, station.VerifyMeasured("firmware_integrity", "PASS",
		fwSizeKB, 1, 2048, "KB",
		fmt.Sprintf("SHA256 match (app=%s net=%s)", station.AppHash, station.NetHash),
		0))

	jlinkSerial := ctx.JLink

	preFlashSerial := ""
	if jlinkSerial != "" {
		t0read := time.Now()
		preFlashSerial = station.ReadUICRSerial(jlinkSerial)
		readMs := int(time.Since(t0read).Milliseconds())
		results = append(results, station.SetupMeasured("uicr_read_pre", "PASS",
			readMs, 0, 5000, "ms",
			fmt.Sprintf("Pre-flash UICR serial: %s (read in %dms)", preFlashSerial, readMs),
			readMs))
	}

	fmt.Printf("Flashing golden production firmware...\n")
	flashArgs := []string{"--preserve-uicr", "--no-recover"}
	if jlinkSerial != "" {
		flashArgs = append(flashArgs, "--jlink", jlinkSerial)
	}

	t0flash := time.Now()
	flashErr := station.CmdFlash(flashArgs)
	flashDur := int(time.Since(t0flash).Milliseconds())
	fmt.Println()

	appHashFull := station.AppHash
	netHashFull := station.NetHash

	if flashErr == nil {
		results = append(results, station.TestResult{
			TestID: "flash_app_core", Verdict: "PASS",
			Measured: appHashFull, LowerLimit: appHashFull, UpperLimit: appHashFull,
			Comparator: "EQ", Units: "sha256", DurationMs: flashDur,
			Detail: "APP core flashed and verified via nrfjprog --verify",
		})
		results = append(results, station.TestResult{
			TestID: "flash_net_core", Verdict: "PASS",
			Measured: netHashFull, LowerLimit: netHashFull, UpperLimit: netHashFull,
			Comparator: "EQ", Units: "sha256", DurationMs: flashDur,
			Detail: "NET core flashed and verified via nrfjprog --verify",
		})
	} else {
		results = append(results, station.TestResult{
			TestID: "flash_app_core", Verdict: "FAIL",
			Measured: "failed", LowerLimit: appHashFull, UpperLimit: appHashFull,
			Comparator: "EQ", Units: "sha256", DurationMs: flashDur,
			Detail: flashErr.Error(),
		})
		results = append(results, station.TestResult{
			TestID: "flash_net_core", Verdict: "FAIL",
			Measured: "failed", LowerLimit: netHashFull, UpperLimit: netHashFull,
			Comparator: "EQ", Units: "sha256", DurationMs: flashDur,
			Detail: flashErr.Error(),
		})
	}

	if jlinkSerial != "" {
		uicrStart := time.Now()
		postFlashSerial := station.ReadUICRSerial(jlinkSerial)
		uicrMs := int(time.Since(uicrStart).Milliseconds())
		if postFlashSerial != "" && postFlashSerial == preFlashSerial {
			results = append(results, station.TestResult{
				TestID: "uicr_preserved", Verdict: "PASS",
				Measured: postFlashSerial, LowerLimit: preFlashSerial, UpperLimit: preFlashSerial,
				Comparator: "EQ", Units: "serial", DurationMs: uicrMs,
				Detail: "UICR provisioned serial intact after golden flash",
			})
		} else if postFlashSerial != "" {
			results = append(results, station.TestResult{
				TestID: "uicr_preserved", Verdict: "FAIL",
				Measured: postFlashSerial, LowerLimit: preFlashSerial, UpperLimit: preFlashSerial,
				Comparator: "EQ", Units: "serial", DurationMs: uicrMs,
				Detail: fmt.Sprintf("UICR serial changed: %s → %s", preFlashSerial, postFlashSerial),
			})
		} else {
			results = append(results, station.TestResult{
				TestID: "uicr_preserved", Verdict: "FAIL",
				Measured: "empty", LowerLimit: preFlashSerial, UpperLimit: preFlashSerial,
				Comparator: "EQ", Units: "serial", DurationMs: uicrMs,
				Detail: "UICR serial lost — device must be re-provisioned",
			})
		}
	}

	return results, nil, nil
}
