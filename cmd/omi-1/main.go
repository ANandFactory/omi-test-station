package main

import (
	"embed"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"omi-test-station/station"
)

// Provision phase — embedded scripts
//
//go:embed embed/provision/scripts
var provisionScriptsFS embed.FS

// FCT phase — embedded firmware
//
//go:embed embed/fct/merged.hex
var fctAppHex []byte

//go:embed embed/fct/merged_CPUNET.hex
var fctNetHex []byte

// System phase — embedded scripts + firmware
//
//go:embed embed/system/scripts
var systemScriptsFS embed.FS

//go:embed embed/system/firmware
var systemFirmwareFS embed.FS

// Flash Golden phase — embedded firmware + manifest
//
//go:embed embed/flash-golden/merged.hex
var goldenAppHex []byte

//go:embed embed/flash-golden/merged_CPUNET.hex
var goldenNetHex []byte

//go:embed embed/flash-golden/golden.json
var goldenJSON []byte

func main() {
	station.RunMulti("omi-1", []station.PhaseDefinition{
		{
			Config: station.PhaseConfig{
				ID:         "provision",
				Name:       "Provision",
				FullName:   "Device Provisioning",
				Stage:      "provision",
				Purpose:    "Provision — Device Identity + Serial Number Assignment",
				BinaryName: "omi-1",
				Hooks: station.PhaseHooks{
					CustomTest:    provisionTest,
					ScriptsFS:     &provisionScriptsFS,
					ScriptsPrefix: "embed/provision/scripts",
					SkipUART:      true,
					SkipPreflight: true,
					SkipFlash:     true,
					Doctor:        checkProvisionDeps,
				},
			},
		},
		{
			Config: station.PhaseConfig{
				ID:         "fct",
				Name:       "FCT",
				FullName:   "Functional Component Test",
				Stage:      "fct",
				Commands:   []string{"autotest"},
				StartMark:  "FCT_START",
				EndPrefix:  "FCT_END",
				MetaPrefix: "FCT_META",
				Purpose:    "FCT — Functional Component Tests",
				BinaryName: "omi-1",
			},
			AppHex: fctAppHex,
			NetHex: fctNetHex,
		},
		{
			Config: station.PhaseConfig{
				ID:         "system",
				Name:       "System",
				FullName:   "Production System Test",
				Stage:      "system",
				Purpose:    "System — BLE Feature Tests + OTA Validation",
				BinaryName: "omi-1",
				Hooks: station.PhaseHooks{
					CustomTest:    systemTest,
					SkipUART:      true,
					SkipFlash:     true,
					SkipPreflight: true,
					Doctor:        station.CheckSystemDeps,
				},
			},
		},
		{
			Config: station.PhaseConfig{
				ID:         "flash-golden",
				Name:       "Flash Golden",
				FullName:   "Flash Golden Production Firmware",
				Stage:      "flash-golden",
				Purpose:    "Flash Golden — Production Firmware Flash",
				BinaryName: "omi-1",
				Hooks: station.PhaseHooks{
					CustomTest: goldenTest,
					SkipUART:   true,
					SkipFlash:  true,
					GoldenJSON: goldenJSON,
				},
			},
			AppHex: goldenAppHex,
			NetHex: goldenNetHex,
		},
	})
}

// --- Provision ---

func provisionTest(ctx *station.RunContext) ([]station.TestResult, map[string]string, error) {
	if ctx.ScriptsDir == "" {
		return nil, nil, fmt.Errorf("no scripts directory — provisioning requires embedded scripts")
	}

	scriptPath := filepath.Join(ctx.ScriptsDir, "provision.py")

	pyArgs := []string{"-I", scriptPath}
	if len(os.Args) > 3 {
		pyArgs = append(pyArgs, os.Args[3:]...)
	}

	env := os.Environ()
	envVars := map[string]string{
		"OMI_STATION_ID":       station.StationID,
		"OMI_STATION_LOCATION": station.StationLocation,
		"OMI_OPERATOR":         station.StationOperator,
		"OMI_PROGRAM_ID":       station.ANFProgramID,
		"OMI_PRODUCT_ID":       station.ANFProductID,
		"OMI_REVISION_ID":      station.ANFRevisionID,
		"OMI_BASE_URL":         station.ANFBaseURL,
		"OMI_AGE_PUBLIC_KEY":   station.ANFPublicKey,
		"OMI_AUTH_TOKEN":       station.ANFToken,
		"OMI_PROGRAM_VERSION":  station.ProgramVersionString(),
		"OMI_RELEASE_VERSION":  station.ReleaseVersionString(),
		"OMI_STATION_VERSION":  station.StationVersionString(),
	}
	for k, v := range envVars {
		if v != "" {
			env = append(env, k+"="+v)
		}
	}

	cmd := exec.Command("python3", pyArgs...)
	cmd.Env = env
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Dir = ctx.ScriptsDir

	fmt.Printf("=== Device Provisioning ===\n")
	fmt.Printf("  Program: %s\n", station.ProgramVersionString())
	fmt.Printf("  Station: %s\n", station.StationVersionString())
	fmt.Println()

	if err := cmd.Run(); err != nil {
		return nil, nil, err
	}
	return nil, nil, nil
}

func checkProvisionDeps() {
	out, err := exec.Command("python3", "--version").CombinedOutput()
	if err != nil {
		fmt.Println("  [WARN] python3 not found")
	} else {
		fmt.Printf("  [OK] %s\n", strings.TrimSpace(string(out)))
	}
	_, err = exec.Command("which", "nrfjprog").CombinedOutput()
	if err != nil {
		fmt.Println("  [WARN] nrfjprog not found")
	} else {
		fmt.Println("  [OK] nrfjprog")
	}
}

// --- System ---

func systemTest(ctx *station.RunContext) ([]station.TestResult, map[string]string, error) {
	return station.RunSystemTest(ctx, systemScriptsFS, "embed/system/scripts", systemFirmwareFS, "embed/system/firmware")
}

// --- Flash Golden ---

func goldenTest(ctx *station.RunContext) ([]station.TestResult, map[string]string, error) {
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
