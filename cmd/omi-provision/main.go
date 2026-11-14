package main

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

func main() {
	station.Run(station.PhaseConfig{
		ID:         "provision",
		Name:       "Provision",
		FullName:   "Device Provisioning",
		Stage:      "provision",
		Commands:   nil,
		Purpose:    "Provision — Device Identity + Serial Number Assignment",
		BinaryName: "omi-provision",
		Hooks: station.PhaseHooks{
			CustomTest:    provisionTest,
			ScriptsFS:     &scriptsFS,
			ScriptsPrefix: "embed/scripts",
			SkipUART:      true,
			SkipPreflight: true,
			SkipFlash:     true,
			Doctor:        checkPython,
		},
	}, nil, nil)
}

func provisionTest(ctx *station.RunContext) ([]station.TestResult, map[string]string, error) {
	if ctx.ScriptsDir == "" {
		return nil, nil, fmt.Errorf("no scripts directory — provisioning requires embedded scripts")
	}

	scriptPath := filepath.Join(ctx.ScriptsDir, "provision.py")

	pyArgs := []string{"-I", scriptPath}
	pyArgs = append(pyArgs, os.Args[2:]...)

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

func checkPython() {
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
