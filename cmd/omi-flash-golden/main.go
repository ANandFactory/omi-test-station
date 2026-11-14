package main

import (
	_ "embed"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"omi-test-station/station"
)

//go:embed embed/merged.hex
var appHex []byte

//go:embed embed/merged_CPUNET.hex
var netHex []byte

//go:embed embed/golden.json
var goldenJSON []byte

var phase = station.PhaseConfig{
	ID:         "flash-golden",
	Name:       "Flash Golden",
	FullName:   "Flash Golden Production Firmware",
	Stage:      "flash-golden",
	Purpose:    "Flash Golden — Production Firmware Flash",
	BinaryName: "omi-flash-golden",
}

func main() {
	if station.StationOnlyFlag == "true" {
		phase.StationOnly = true
	}
	station.Init(phase, appHex, netHex)

	if err := station.VerifyGoldenManifest(goldenJSON, appHex, netHex); err != nil {
		fmt.Fprintf(os.Stderr, "GOLDEN INTEGRITY ERROR: %v\n", err)
		os.Exit(99)
	}

	if err := station.VerifyEmbeddedAssets(); err != nil {
		fmt.Fprintf(os.Stderr, "INTEGRITY ERROR: %v\n", err)
		os.Exit(99)
	}

	if len(os.Args) < 2 {
		printUsage()
		os.Exit(2)
	}

	cmd := os.Args[1]
	args := os.Args[2:]

	switch cmd {
	case "flash":
		if err := station.CmdFlash(args); err != nil {
			fmt.Fprintf(os.Stderr, "flash: %v\n", err)
			os.Exit(1)
		}
	case "all":
		if err := cmdAll(args); err != nil {
			fmt.Fprintf(os.Stderr, "all: %v\n", err)
			os.Exit(1)
		}
	case "upload":
		if err := station.CmdUpload(args); err != nil {
			fmt.Fprintf(os.Stderr, "upload: %v\n", err)
			os.Exit(1)
		}
	case "describe":
		station.CmdDescribe()
	case "doctor":
		station.CmdDoctor()
	case "ports":
		if err := station.CmdPorts(); err != nil {
			fmt.Fprintf(os.Stderr, "ports: %v\n", err)
			os.Exit(1)
		}
	case "info":
		station.PrintInfo()
	case "version":
		fmt.Printf("Program:  %s\n", station.ProgramVersionString())
		fmt.Printf("Station:  %s\n", station.StationVersionString())
		fmt.Printf("Firmware: %s\n", station.FwVersionString())
	case "help", "-h", "--help":
		printUsage()
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n\n", cmd)
		printUsage()
		os.Exit(2)
	}
}

func cmdAll(args []string) error {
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
	fmt.Printf("  omi-flash-golden — Flash Production Firmware\n")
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
			TestID:     "flash_app_core",
			Verdict:    "PASS",
			Measured:   appHashFull,
			LowerLimit: appHashFull,
			UpperLimit: appHashFull,
			Comparator: "EQ",
			Units:      "sha256",
			DurationMs: flashDur,
			Detail:     "APP core (MCUboot bootloader + application) flashed and verified via nrfjprog --verify",
		})
		results = append(results, station.TestResult{
			TestID:     "flash_net_core",
			Verdict:    "PASS",
			Measured:   netHashFull,
			LowerLimit: netHashFull,
			UpperLimit: netHashFull,
			Comparator: "EQ",
			Units:      "sha256",
			DurationMs: flashDur,
			Detail:     "NET core flashed and verified via nrfjprog --verify",
		})
	} else {
		results = append(results, station.TestResult{
			TestID:     "flash_app_core",
			Verdict:    "FAIL",
			Measured:   "failed",
			LowerLimit: appHashFull,
			UpperLimit: appHashFull,
			Comparator: "EQ",
			Units:      "sha256",
			DurationMs: flashDur,
			Detail:     flashErr.Error(),
		})
		results = append(results, station.TestResult{
			TestID:     "flash_net_core",
			Verdict:    "FAIL",
			Measured:   "failed",
			LowerLimit: netHashFull,
			UpperLimit: netHashFull,
			Comparator: "EQ",
			Units:      "sha256",
			DurationMs: flashDur,
			Detail:     flashErr.Error(),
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
		if postFlashSerial != "" && postFlashSerial == preFlashSerial {
			results = append(results, station.TestResult{
				TestID:     "uicr_preserved",
				Verdict:    "PASS",
				Measured:   postFlashSerial,
				LowerLimit: preFlashSerial,
				UpperLimit: preFlashSerial,
				Comparator: "EQ",
				Units:      "serial",
				DurationMs: int(time.Since(uicrStart).Milliseconds()),
				Detail:     "UICR provisioned serial intact after golden flash",
			})
		} else if postFlashSerial != "" {
			results = append(results, station.TestResult{
				TestID:     "uicr_preserved",
				Verdict:    "FAIL",
				Measured:   postFlashSerial,
				LowerLimit: preFlashSerial,
				UpperLimit: preFlashSerial,
				Comparator: "EQ",
				Units:      "serial",
				DurationMs: int(time.Since(uicrStart).Milliseconds()),
				Detail:     fmt.Sprintf("UICR serial changed: %s → %s", preFlashSerial, postFlashSerial),
			})
		} else {
			results = append(results, station.TestResult{
				TestID:     "uicr_preserved",
				Verdict:    "FAIL",
				Measured:   "empty",
				LowerLimit: preFlashSerial,
				UpperLimit: preFlashSerial,
				Comparator: "EQ",
				Units:      "serial",
				DurationMs: int(time.Since(uicrStart).Milliseconds()),
				Detail:     "UICR serial lost — device must be re-provisioned",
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
	if err := os.MkdirAll(runDir, 0755); err != nil {
		return fmt.Errorf("create run dir: %w", err)
	}

	fctData := station.FCTResults{
		Timestamp:  now.Format(time.RFC3339),
		Results:    results,
		Summary:    summary,
		GroupOrder: []string{"Verify", "Setup", "Firmware Flash"},
	}
	fctJSON, _ := json.MarshalIndent(fctData, "", "  ")
	if err := os.WriteFile(filepath.Join(runDir, "flash-golden_results.json"), fctJSON, 0644); err != nil {
		return fmt.Errorf("write results: %w", err)
	}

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
		RunID:          runName,
		Timestamp:      now.Format(time.RFC3339),
		ProgramID:      station.ProgramID,
		Stage:          "flash-golden",
		Purpose:        "Flash Golden — Production Firmware Flash",
		DeviceID:       deviceID,
		SerialNumber:   serialNumber,
		HWIDs:          hwIDs,
		Board:          *board,
		Firmware:       station.FwVersionString(),
		FWHash:         station.HashAppHex,
		Host:           station.StationID,
		Operator:       station.StationOperator,
		Location:       station.StationLocation,
		PartNumber:     "OMI-CV1-NRF5340",
		ProductName:    station.FirstNonEmpty(station.ProductName, "Omi CV1 Wearable"),
		ReleaseVersion:   station.ReleaseVersionString(),
		ReleaseID:        station.ReleaseIDString(),
		ProgramReleaseID: station.ReleaseIDString(),
		ProgramVer:     station.ProgramVersionString(),
		StationVer:     station.StationVersionString(),
		Overall:        summary.Verdict,
		Passed:         summary.Pass,
		Failed:         summary.Fail,
		Skipped:        summary.Skip,
		Total:          summary.Total,
		ElapsedS:       elapsed,
		Gates:          map[string]station.Gate{"flash-golden": {Verdict: summary.Verdict}},
		FirmwareHashes: map[string]string{
			"APP (merged.hex)":        station.HashAppHex,
			"NET (merged_CPUNET.hex)": station.HashNetHex,
		},
	}

	manifestJSON, _ := json.MarshalIndent(manifest, "", "  ")
	if err := os.WriteFile(filepath.Join(runDir, "manifest.json"), manifestJSON, 0644); err != nil {
		return fmt.Errorf("write manifest: %w", err)
	}

	fmt.Printf("%s\n", strings.Repeat("=", 50))
	fmt.Printf("Flash Golden: %dP / %dF / %dS  Overall: %s\n",
		summary.Pass, summary.Fail, summary.Skip, summary.Verdict)
	fmt.Printf("%s\n", strings.Repeat("=", 50))
	for _, r := range results {
		icon := map[string]string{"PASS": "P", "FAIL": "F", "SKIP": "S"}[r.Verdict]
		if icon == "" {
			icon = "?"
		}
		measured := fmt.Sprintf("%v", r.Measured)
		expected := fmt.Sprintf("%v", r.LowerLimit)
		if r.Units == "sha256" && len(measured) > 12 {
			measured = measured[:12]
		}
		if r.Units == "sha256" && len(expected) > 12 {
			expected = expected[:12]
		}
		if expected != "" && expected != "<nil>" {
			eq := "=="
			if measured != expected {
				eq = "!="
			}
			fmt.Printf("  [%s] %-20s  expected: %s %s measured: %s\n", icon, r.TestID, expected, eq, measured)
		} else {
			fmt.Printf("  [%s] %-20s  %s\n", icon, r.TestID, measured)
		}
	}

	uploadPath := runDir
	if hasEncrypt {
		fmt.Printf("\n[%d/%d] Encrypt results\n", step, steps)
		agePath, err := station.EncryptRunDir(runDir)
		if err != nil {
			return fmt.Errorf("encrypt: %w", err)
		}
		fmt.Printf("  Encrypted: %s\n", agePath)
		if err := os.RemoveAll(runDir); err != nil {
			fmt.Fprintf(os.Stderr, "  warning: could not remove plaintext dir: %v\n", err)
		}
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
	fmt.Printf("  Flash Golden pipeline complete in %.1fs\n", time.Since(start).Seconds())
	fmt.Println(strings.Repeat("=", 60))

	return nil
}

func printUsage() {
	sid := station.StationID
	if sid == "" {
		sid = "(NOT SET)"
	}
	fmt.Printf(`omi-flash-golden %s — Omi CV1 Flash Golden Production Firmware
Station: %s | Firmware: %s

Usage:
  omi-flash-golden <command> [options]

Commands:
  flash       Flash production firmware to device (preserves UICR serial)
  all         Full pipeline: flash → verify → encrypt → upload
  upload      Upload encrypted .age run to server
  describe    Show embedded contents, firmware versions, and checksums
  doctor      Check prerequisites (nrfjprog, J-Link)
  ports       List available serial ports
  info        Show station identity, firmware hashes, security config
  version     Print version
  help        Print this help

Options (apply to flash, all):
  --jlink <serial>    J-Link serial number (auto-detected if not set)

Options (all):
  --dut-id <id>       Device under test identifier (default: DUT001)
  --board <name>      Board name for reports (default: "Omi CV1")
  --output <dir>      Output directory for runs (default: ./runs)
  --no-upload         Skip upload step
  --server <url>      Override server URL

This is the final manufacturing step. The device must already be
provisioned (UICR serial present). Flash uses --sectorerase to
preserve the provisioned serial number.
`, station.Version, sid, station.FwVersionString())
}
