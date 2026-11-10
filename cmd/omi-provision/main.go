package main

import (
	"embed"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"omi-test-station/station"
)

//go:embed embed/scripts
var scriptsFS embed.FS

var phase = station.PhaseConfig{
	ID:         "provision",
	Name:       "Provision",
	FullName:   "Device Provisioning",
	Stage:      "provision",
	Commands:   nil,
	Purpose:    "Provision — Device Identity + Serial Number Assignment",
	BinaryName: "omi-provision",
}

func main() {
	station.Init(phase, nil, nil)

	if len(os.Args) < 2 {
		printUsage()
		os.Exit(2)
	}

	cmd := os.Args[1]
	args := os.Args[2:]

	switch cmd {
	case "run", "all":
		if err := cmdRun(args); err != nil {
			fmt.Fprintf(os.Stderr, "run: %v\n", err)
			os.Exit(1)
		}
	case "upload":
		if err := station.CmdUpload(args); err != nil {
			fmt.Fprintf(os.Stderr, "upload: %v\n", err)
			os.Exit(1)
		}
	case "releases":
		if err := station.CmdReleases(args); err != nil {
			fmt.Fprintf(os.Stderr, "releases: %v\n", err)
			os.Exit(1)
		}
	case "ports":
		if err := station.CmdPorts(); err != nil {
			fmt.Fprintf(os.Stderr, "ports: %v\n", err)
			os.Exit(1)
		}
	case "doctor":
		station.CmdDoctor()
		checkPython()
	case "info":
		station.PrintInfo()
	case "version":
		fmt.Printf("Program:  %s\n", station.ProgramVersionString())
		fmt.Printf("Station:  %s\n", station.StationVersionString())
	case "help", "-h", "--help":
		printUsage()
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n\n", cmd)
		printUsage()
		os.Exit(2)
	}
}

func printUsage() {
	fmt.Println("omi-provision — Device Provisioning (chip UID → serial → UICR)")
	fmt.Println()
	fmt.Println("Commands:")
	fmt.Println("  run        Provision device (recover → read UID → mint serial → write UICR)")
	fmt.Println("  upload     Upload encrypted results")
	fmt.Println("  releases   List releases")
	fmt.Println("  ports      Show serial ports")
	fmt.Println("  doctor     Check prerequisites")
	fmt.Println("  info       Show station info")
	fmt.Println("  version    Show version")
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

func extractScripts() (string, error) {
	tmpDir, err := os.MkdirTemp("", "omi-provision-scripts-*")
	if err != nil {
		return "", err
	}
	err = fs.WalkDir(scriptsFS, "embed/scripts", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel("embed/scripts", path)
		dest := filepath.Join(tmpDir, rel)
		if d.IsDir() {
			return os.MkdirAll(dest, 0755)
		}
		if d.Name() == ".gitkeep" {
			return nil
		}
		data, err := scriptsFS.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(dest, data, 0644)
	})
	return tmpDir, err
}

func cmdRun(args []string) error {
	if err := station.ValidateStation(); err != nil {
		return err
	}

	cfg := station.LoadConfig("config.toml")
	station.ApplyConfigFallbacks(cfg)

	scriptsDir, err := extractScripts()
	if err != nil {
		return fmt.Errorf("extract scripts: %w", err)
	}
	defer os.RemoveAll(scriptsDir)

	scriptPath := filepath.Join(scriptsDir, "provision.py")

	pyArgs := []string{"-I", scriptPath}
	pyArgs = append(pyArgs, args...)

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

	if cfg.JLink != "" {
		env = append(env, "JLINK_SNR="+cfg.JLink)
	}

	cmd := exec.Command("python3", pyArgs...)
	cmd.Env = env
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Dir = scriptsDir

	fmt.Printf("=== Device Provisioning ===\n")
	fmt.Printf("  Program: %s\n", station.ProgramVersionString())
	fmt.Printf("  Station: %s\n", station.StationVersionString())
	fmt.Println()

	return cmd.Run()
}
