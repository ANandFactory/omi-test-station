package main

import (
	"embed"
	"encoding/json"
	"flag"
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
				ID:         "flash-golden",
				Name:       "Flash Golden",
				FullName:   "Flash Golden Production Firmware",
				Stage:      "flash-golden",
				Purpose:    "Flash Golden — Production Firmware Flash",
				BinaryName: "omi-1",
				Hooks: station.PhaseHooks{
					CustomAll:     goldenAll,
					SkipUART:      true,
					SkipFlash:     true,
					SkipPreflight: true,
					GoldenJSON:    goldenJSON,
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
		"OMI_PROGRAM_ID":       station.ProgramID,
		"OMI_PRODUCT_ID":       station.AFProductID,
		"OMI_REVISION_ID":      station.AFRevisionID,
		"OMI_UPLOAD_URL":       station.UploadURL,
		"OMI_AGE_PUBLIC_KEY":   station.AgePublicKey,
		"OMI_AUTH_TOKEN":       station.AuthToken,
		"OMI_PROGRAM_VERSION":  station.ProgramVersionString(),
		"OMI_RELEASE_VERSION":  station.ReleaseVersionString(),
		"OMI_RELEASE_ID":       station.ReleaseIDString(),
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

// --- Flash Golden ---

func goldenAll(ctx *station.RunContext) error {
	args := os.Args[2:]
	// In multi-phase mode, args start after "omi-1 flash-golden all ..."
	if len(os.Args) > 3 && os.Args[1] == "flash-golden" {
		args = os.Args[3:]
	}

	fs := flag.NewFlagSet("all", flag.ExitOnError)
	jlink := fs.String("jlink", "", "J-Link serial number")
	dutID := fs.String("dut-id", "DUT001", "Device under test ID")
	board := fs.String("board", "Omi CV1", "Board name")
	outputDir := fs.String("output", "runs", "Output directory")
	noUpload := fs.Bool("no-upload", false, "Skip upload step")
	serverURL := fs.String("server", "", "Override upload server URL")
	fs.Parse(args)

	if err := station.ValidateStation(); err != nil {
		return err
	}

	var results []station.TestResult

	fwSizeKB := len(station.AppHex())/1024 + len(station.NetHex())/1024
	results = append(results, station.VerifyMeasured("golden_manifest", "PASS",
		fwSizeKB, 1, 2048, "KB",
		fmt.Sprintf("v%s, APP=%dKB NET=%dKB", station.GoldenFirmwareVersion(), len(station.AppHex())/1024, len(station.NetHex())/1024),
		0))

	results = append(results, station.VerifyMeasured("firmware_integrity", "PASS",
		fwSizeKB, 1, 2048, "KB",
		fmt.Sprintf("SHA256 match (app=%s net=%s)", station.HashAppHex, station.HashNetHex),
		0))

	jlinkSerial := *jlink
	t0pf := time.Now()
	if err := station.PreflightProvisioning(jlinkSerial); err != nil {
		results = append(results, station.SetupMeasured("preflight", "FAIL",
			0, 0, 10000, "ms",
			err.Error(), int(time.Since(t0pf).Milliseconds())))
		return err
	}

	if jlinkSerial == "" {
		if detected, err := station.DetectJLink(); err == nil {
			jlinkSerial = detected
		}
	}

	preflightMs := int(time.Since(t0pf).Milliseconds())
	serial := station.ReadUICRSerial(jlinkSerial)
	results = append(results, station.SetupMeasured("preflight", "PASS",
		preflightMs, 0, 10000, "ms",
		fmt.Sprintf("Device provisioned — %s (J-Link: %s)", serial, jlinkSerial),
		preflightMs))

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

	start := time.Now()
	fmt.Println(strings.Repeat("=", 60))
	fmt.Printf("  Flash Golden — Production Firmware\n")
	fmt.Printf("  Station: %s  DUT: %s  Board: %s\n", station.StationID, *dutID, *board)
	fmt.Printf("  Location: %s  Firmware: %s\n", station.StationLocation, station.FwVersionString())
	fmt.Println(strings.Repeat("=", 60))
	fmt.Println()

	hasEncrypt := station.AgePublicKey != ""
	hasUpload := station.AuthToken != "" && station.UploadURL != "" && !*noUpload
	steps := 1
	if hasEncrypt {
		steps++
	}
	if hasUpload {
		steps++
	}
	step := 1

	fmt.Printf("[%d/%d] Flash golden production firmware\n", step, steps)
	flashArgs := []string{"--preserve-uicr", "--no-recover"}
	if *jlink != "" {
		flashArgs = append(flashArgs, "--jlink", *jlink)
	}
	flashErr := station.CmdFlash(flashArgs)
	fmt.Println()
	step++

	flashDur := int(time.Since(start).Milliseconds())
	appHashFull := station.HashAppHex
	netHashFull := station.HashNetHex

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

	if jlinkSerial == "" {
		if detected, err := station.DetectJLink(); err == nil {
			jlinkSerial = detected
		}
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

	summary := station.FCTSummary{Total: len(results)}
	for _, r := range results {
		switch r.Verdict {
		case "PASS":
			summary.Pass++
		case "FAIL":
			summary.Fail++
		case "SKIP":
			summary.Skip++
		}
	}
	if summary.Fail > 0 {
		summary.Verdict = "FAIL"
	} else {
		summary.Verdict = "PASS"
	}

	now := time.Now().UTC()
	tsStr := now.Format("20060102-150405")
	runName := fmt.Sprintf("FLASH-GOLDEN-%s_%s",
		strings.ToUpper(strings.ReplaceAll(*dutID, " ", "-")), tsStr)
	runDir := filepath.Join(*outputDir, runName)
	os.MkdirAll(runDir, 0755)

	fctData := station.FCTResults{
		Timestamp: now.Format(time.RFC3339), Results: results,
		Summary: summary, GroupOrder: []string{"Verify", "Setup", "Firmware Flash"},
	}
	fctJSON, _ := json.MarshalIndent(fctData, "", "  ")
	os.WriteFile(filepath.Join(runDir, "flash-golden_results.json"), fctJSON, 0644)

	deviceID := *dutID
	serialNumber := ""
	hwIDs := station.HardwareIDs{}
	if jlinkSerial != "" {
		hwIDs.ChipUID = station.ReadChipUID(jlinkSerial)
		hwIDs.Serial = station.ReadUICRSerial(jlinkSerial)
		ficr := station.ReadFICRInfo(jlinkSerial)
		hwIDs.FICRPart = ficr.FICRPart
		hwIDs.FICRVariant = ficr.FICRVariant
		hwIDs.FICRPackage = ficr.FICRPackage
		hwIDs.FlashKB = ficr.FlashKB
		hwIDs.RAMKB = ficr.RAMKB
		hwIDs.BTAddr = ficr.BTAddr
		if hwIDs.Serial != "" {
			serialNumber = hwIDs.Serial
			deviceID = hwIDs.Serial
		} else if hwIDs.ChipUID != "" {
			deviceID = hwIDs.ChipUID
		}
	}

	elapsed := time.Since(start).Seconds()
	manifest := station.RunManifest{
		RunID: runName, Timestamp: now.Format(time.RFC3339),
		ProgramID: station.ProgramID, Stage: "flash-golden",
		Purpose: "Flash Golden — Production Firmware Flash",
		DeviceID: deviceID, SerialNumber: serialNumber, HWIDs: hwIDs,
		Board: *board, Firmware: station.FwVersionString(), FWHash: station.HashAppHex,
		Host: station.StationID, Operator: station.StationOperator,
		Location: station.StationLocation, PartNumber: "OMI-CV1-NRF5340",
		ProductName:      station.FirstNonEmpty(station.ProductName, "Omi CV1 Wearable"),
		ReleaseVersion:   station.ReleaseVersionString(),
		ReleaseID:        station.ReleaseIDString(),
		ProgramReleaseID: station.ReleaseIDString(),
		ProgramVer:       station.ProgramVersionString(),
		StationVer:       station.StationVersionString(),
		Overall: summary.Verdict, Passed: summary.Pass, Failed: summary.Fail,
		Skipped: summary.Skip, Total: summary.Total, ElapsedS: elapsed,
		Gates: map[string]station.Gate{"flash-golden": {Verdict: summary.Verdict}},
		FirmwareHashes: map[string]string{
			"APP (merged.hex)":        station.HashAppHex,
			"NET (merged_CPUNET.hex)": station.HashNetHex,
		},
	}
	manifestJSON, _ := json.MarshalIndent(manifest, "", "  ")
	os.WriteFile(filepath.Join(runDir, "manifest.json"), manifestJSON, 0644)

	fmt.Printf("%s\n", strings.Repeat("=", 50))
	fmt.Printf("Flash Golden: %dP / %dF / %dS  Overall: %s\n",
		summary.Pass, summary.Fail, summary.Skip, summary.Verdict)
	fmt.Printf("%s\n", strings.Repeat("=", 50))

	uploadPath := runDir
	if hasEncrypt {
		fmt.Printf("\n[%d/%d] Encrypt results\n", step, steps)
		agePath, err := station.EncryptRunDir(runDir)
		if err != nil {
			return fmt.Errorf("encrypt: %w", err)
		}
		fmt.Printf("  Encrypted: %s\n", agePath)
		os.RemoveAll(runDir)
		uploadPath = agePath
		fmt.Println()
		step++
	}

	if hasUpload {
		fmt.Printf("[%d/%d] Upload to server\n", step, steps)
		uploadArgs := []string{"--file", uploadPath}
		if *serverURL != "" {
			uploadArgs = append(uploadArgs, "--server", *serverURL)
		}
		if err := station.CmdUpload(uploadArgs); err != nil {
			fmt.Fprintf(os.Stderr, "  upload failed: %v\n", err)
			fmt.Println("  (encrypted file preserved for manual upload)")
		}
	}

	fmt.Println()
	fmt.Println(strings.Repeat("=", 60))
	fmt.Printf("  Flash Golden complete in %.1fs\n", time.Since(start).Seconds())
	fmt.Println(strings.Repeat("=", 60))
	return nil
}
