package station

import (
	"flag"
	"fmt"
	"os"
	"strings"
	"time"
)

func CmdAll(args []string) error {
	phase := ActivePhase()

	fs := flag.NewFlagSet("all", flag.ExitOnError)
	uart := fs.String("uart", "", "UART device path")
	jlink := fs.String("jlink", "", "J-Link serial number")
	baud := fs.Int("baud", 230400, "UART baud rate")
	dutID := fs.String("dut-id", "DUT001", "Device under test ID")
	board := fs.String("board", "Omi CV1", "Board name")
	outputDir := fs.String("output", "runs", "Output directory")
	timeout := fs.Int("timeout", 120, "Test timeout in seconds")
	noFlash := fs.Bool("no-flash", false, "Skip flash step")
	preserveUICR := fs.Bool("preserve-uicr", false, "Use --sectorerase + --no-recover to preserve provisioned serial in UICR")
	noUpload := fs.Bool("no-upload", false, "Skip upload step")
	serverURL := fs.String("server", "", "Override upload server URL")
	fs.Parse(args)

	if err := ValidateStation(); err != nil {
		return err
	}

	skipFlash := *noFlash || phase.Hooks.SkipFlash
	hasEncrypt := AgePublicKey != ""
	hasUpload := AuthToken != "" && UploadURL != "" && !*noUpload
	steps := 1
	if !skipFlash {
		steps++
	}
	if hasEncrypt {
		steps++
	}
	if hasUpload {
		steps++
	}

	jlinkSerial := *jlink
	if jlinkSerial == "" {
		if detected, err := DetectJLink(); err == nil && detected != "" {
			jlinkSerial = detected
		}
	}
	if err := PreflightProvisioning(jlinkSerial); err != nil {
		return err
	}

	start := time.Now()
	fmt.Println(strings.Repeat("=", 60))
	fmt.Printf("  %s — Full Pipeline  [Station: %s]\n", phase.BinaryName, StationID)
	fmt.Printf("  Phase: %s  DUT: %s  Board: %s\n", phase.Name, *dutID, *board)
	fmt.Printf("  Location: %s\n", StationLocation)
	fmt.Println(strings.Repeat("=", 60))
	fmt.Println()

	step := 1

	var flashSetup []TestResult
	if !skipFlash {
		fmt.Printf("[%d/%d] Flash %s firmware\n", step, steps, phase.Name)
		t0flash := time.Now()
		var flashArgs []string
		if *jlink != "" {
			flashArgs = append(flashArgs, "--jlink", *jlink)
		}
		if *preserveUICR {
			flashArgs = append(flashArgs, "--preserve-uicr", "--no-recover")
		}
		if err := CmdFlash(flashArgs); err != nil {
			flashSetup = append(flashSetup, SetupMeasured("flash", "FAIL",
				0, 0.1, 120.0, "seconds",
				err.Error(), int(time.Since(t0flash).Milliseconds())))
			return fmt.Errorf("flash step: %w", err)
		}
		flashMs := int(time.Since(t0flash).Milliseconds())
		flashSec := float64(flashMs) / 1000.0
		fwSizeKB := len(AppHex())/1024 + len(NetHex())/1024
		detail := fmt.Sprintf("%.1fs, APP+NET %dKB (sha256=%s)", flashSec, fwSizeKB, HashAppHex)
		if HashAppHex == "" {
			detail = fmt.Sprintf("%.1fs, APP+NET cores flashed and verified", flashSec)
		}
		flashSetup = append(flashSetup, SetupMeasured("flash", "PASS",
			flashSec, 0.1, 120.0, "seconds",
			detail, flashMs))
		fmt.Println()
		time.Sleep(1 * time.Second)
		step++
	}

	fmt.Printf("[%d/%d] Run %s tests\n", step, steps, phase.Name)
	runArgs := []string{
		"--baud", fmt.Sprintf("%d", *baud),
		"--dut-id", *dutID,
		"--board", *board,
		"--output", *outputDir,
		"--timeout", fmt.Sprintf("%d", *timeout),
		"--no-encrypt",
		"--skip-preflight",
	}
	if *uart != "" {
		runArgs = append(runArgs, "--uart", *uart)
	}
	if *jlink != "" {
		runArgs = append(runArgs, "--jlink", *jlink)
	}
	if err := CmdRun(runArgs); err != nil {
		return fmt.Errorf("run step: %w", err)
	}
	fmt.Println()
	step++

	runDir, err := findLatestRun(*outputDir, *dutID, phase.ID)
	if err == nil && len(flashSetup) > 0 {
		if injectErr := InjectResultsIntoRun(runDir, flashSetup, nil, phase.ID); injectErr != nil {
			fmt.Fprintf(os.Stderr, "  warning: could not inject flash results: %v\n", injectErr)
		}
	}
	if err != nil {
		return fmt.Errorf("find run dir: %w", err)
	}
	uploadPath := runDir
	if hasEncrypt {
		fmt.Printf("[%d/%d] Encrypt results\n", step, steps)
		agePath, err := EncryptRunDir(runDir)
		if err != nil {
			return fmt.Errorf("encrypt: %w", err)
		}
		fmt.Printf("  Encrypted: %s\n", agePath)
		if err := os.RemoveAll(runDir); err != nil {
			fmt.Fprintf(os.Stderr, "  warning: could not remove plaintext dir: %v\n", err)
		} else {
			fmt.Println("  Plaintext removed")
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
		if err := CmdUpload(uploadArgs); err != nil {
			fmt.Fprintf(os.Stderr, "  upload failed: %v\n", err)
			fmt.Println("  (encrypted file preserved for manual upload)")
		}
	}

	elapsed := time.Since(start)
	fmt.Println()
	fmt.Println(strings.Repeat("=", 60))
	fmt.Printf("  %s pipeline complete in %.1fs\n", phase.Name, elapsed.Seconds())
	fmt.Println(strings.Repeat("=", 60))

	return nil
}

func findLatestRun(outputDir, dutID, phaseID string) (string, error) {
	dutUpper := strings.ToUpper(strings.ReplaceAll(dutID, " ", "-"))
	var prefix string
	if phaseID == "fct" || phaseID == "" {
		prefix = dutUpper + "_"
	} else {
		prefix = strings.ToUpper(phaseID) + "-" + dutUpper + "_"
	}

	entries, err := readDirSorted(outputDir)
	if err != nil {
		return "", fmt.Errorf("list runs: %w", err)
	}

	for i := len(entries) - 1; i >= 0; i-- {
		name := entries[i]
		if strings.HasPrefix(name, prefix) {
			return outputDir + "/" + name, nil
		}
	}

	if len(entries) > 0 {
		return outputDir + "/" + entries[len(entries)-1], nil
	}

	return "", fmt.Errorf("no run directories found in %s for phase %s", outputDir, phaseID)
}

func readDirSorted(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}
	return names, nil
}
