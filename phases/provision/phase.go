package provision

import (
	"embed"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"omi-test-station/station"
)

//go:embed embed/scripts
var scriptsFS embed.FS

func Phase() station.PhaseDefinition {
	return station.PhaseDefinition{
		Config: station.PhaseConfig{
			ID:         "provision",
			Name:       "Provision",
			FullName:   "Device Provisioning",
			Stage:      "provision",
			Purpose:    "Provision — Device Identity + Serial Number Assignment",
			BinaryName: "omi-provision",
			Hooks: station.PhaseHooks{
				CustomTest:    provisionTest,
				ScriptsFS:     &scriptsFS,
				ScriptsPrefix: "embed/scripts",
				SkipUART:      true,
				SkipPreflight: true,
				SkipFlash:     true,
				Doctor:        checkDeps,
			},
		},
	}
}

func provisionTest(ctx *station.RunContext) ([]station.TestResult, map[string]string, error) {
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

	chipUID := station.ReadChipUID(jlink)
	serial := station.ReadUICRSerial(jlink)

	if serial != "" {
		fmt.Printf("  Chip UID:  %s\n", chipUID)
		fmt.Printf("  Serial:    %s\n", serial)
		fmt.Printf("  Status:    already provisioned — verifying identity\n\n")

		var results []station.TestResult

		results = append(results, station.VerifyMeasured("probe_jlink", "PASS",
			jlink, jlink, jlink, "",
			fmt.Sprintf("J-Link probe %s", jlink), 0))

		uidVerdict := "PASS"
		if chipUID == "" {
			uidVerdict = "FAIL"
		}
		results = append(results, station.VerifyMeasured("read_chip_uid", uidVerdict,
			chipUID, "", "", "",
			fmt.Sprintf("FICR DEVICEID %s", chipUID), 0))

		results = append(results, station.VerifyMeasured("read_uicr_serial", "PASS",
			serial, serial, serial, "",
			fmt.Sprintf("UICR magic 0x4F4D4931 + serial %s", serial), 0))

		validFormat := strings.HasPrefix(serial, "DEV-") || strings.HasPrefix(serial, "OMI-")
		fmtVerdict := "PASS"
		if !validFormat {
			fmtVerdict = "FAIL"
		}
		results = append(results, station.VerifyMeasured("serial_format", fmtVerdict,
			serial, "", "", "",
			fmt.Sprintf("Format check: prefix=%s", serial[:4]), 0))

		meta := map[string]string{
			"serial":   serial,
			"chip_uid": chipUID,
		}
		return results, meta, nil
	}

	fmt.Printf("  Chip UID:  %s\n", chipUID)
	fmt.Printf("  Serial:    (not provisioned)\n")
	fmt.Printf("  Status:    running provisioning\n\n")

	if ctx.ScriptsDir == "" {
		return nil, nil, fmt.Errorf("no scripts directory — provisioning requires embedded scripts")
	}

	scriptPath := filepath.Join(ctx.ScriptsDir, "provision.py")
	pyArgs := []string{"-I", scriptPath}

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

	if err := cmd.Run(); err != nil {
		return nil, nil, err
	}

	return nil, nil, nil
}

func checkDeps() {
	out, err := exec.Command("python3", "--version").CombinedOutput()
	if err != nil {
		fmt.Println("  [WARN] python3 not found")
	} else {
		fmt.Printf("  [OK] %s\n", strings.TrimSpace(string(out)))
	}
	_, err = exec.Command("which", "nrfjprog").CombinedOutput()
	if err != nil {
		fmt.Println("  [WARN] nrfjprog not found (required for device provisioning)")
	} else {
		fmt.Println("  [OK] nrfjprog")
	}
}
