package station

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

var Version = "1.3.0" // fallback; overridden by StationVersion at runtime

func Run(phase PhaseConfig, app, net []byte) {
	if StationOnlyFlag == "true" {
		phase.StationOnly = true
	}
	Init(phase, app, net)

	if len(phase.Hooks.GoldenJSON) > 0 {
		if err := VerifyGoldenManifest(phase.Hooks.GoldenJSON, app, net); err != nil {
			fmt.Fprintf(os.Stderr, "GOLDEN INTEGRITY ERROR: %v\n", err)
			os.Exit(99)
		}
	}

	if err := VerifyEmbeddedAssets(); err != nil {
		fmt.Fprintf(os.Stderr, "INTEGRITY ERROR: %v\n", err)
		os.Exit(99)
	}

	if len(os.Args) < 2 {
		PrintUsage()
		os.Exit(2)
	}

	cmd := os.Args[1]
	args := os.Args[2:]

	switch cmd {
	case "flash":
		if err := CmdFlash(args); err != nil {
			fmt.Fprintf(os.Stderr, "flash: %v\n", err)
			os.Exit(1)
		}
	case "run":
		if err := CmdRun(args); err != nil {
			fmt.Fprintf(os.Stderr, "run: %v\n", err)
			os.Exit(1)
		}
	case "all":
		if phase.Hooks.CustomAll != nil {
			ctx := &RunContext{Phase: phase}
			if err := phase.Hooks.CustomAll(ctx); err != nil {
				fmt.Fprintf(os.Stderr, "all: %v\n", err)
				os.Exit(1)
			}
		} else {
			if err := CmdAll(args); err != nil {
				fmt.Fprintf(os.Stderr, "all: %v\n", err)
				os.Exit(1)
			}
		}
	case "upload":
		if err := CmdUpload(args); err != nil {
			fmt.Fprintf(os.Stderr, "upload: %v\n", err)
			os.Exit(1)
		}
	case "dump":
		if phase.StationOnly {
			fmt.Fprintf(os.Stderr, "unknown command: %s\n\n", cmd)
			PrintUsage()
			os.Exit(2)
		}
		if err := CmdDump(args); err != nil {
			fmt.Fprintf(os.Stderr, "dump: %v\n", err)
			os.Exit(1)
		}
	case "patch":
		if phase.StationOnly {
			fmt.Fprintf(os.Stderr, "unknown command: %s\n\n", cmd)
			PrintUsage()
			os.Exit(2)
		}
		if err := CmdPatch(args); err != nil {
			fmt.Fprintf(os.Stderr, "patch: %v\n", err)
			os.Exit(1)
		}
	case "releases":
		if phase.StationOnly {
			fmt.Fprintf(os.Stderr, "unknown command: %s\n\n", cmd)
			PrintUsage()
			os.Exit(2)
		}
		if err := CmdReleases(args); err != nil {
			fmt.Fprintf(os.Stderr, "releases: %v\n", err)
			os.Exit(1)
		}
	case "ports":
		if err := CmdPorts(); err != nil {
			fmt.Fprintf(os.Stderr, "ports: %v\n", err)
			os.Exit(1)
		}
	case "describe":
		CmdDescribe()
	case "doctor":
		CmdDoctor()
		if phase.Hooks.Doctor != nil {
			phase.Hooks.Doctor()
		}
	case "info":
		PrintInfo()
	case "version":
		fmt.Printf("Program:  %s\n", ProgramVersionString())
		fmt.Printf("Station:  %s\n", StationVersionString())
		fmt.Printf("Firmware: %s\n", FwVersionString())
	case "help", "-h", "--help":
		PrintUsage()
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n\n", cmd)
		PrintUsage()
		os.Exit(2)
	}
}

func PrintInfo() {
	phase := ActivePhase()
	bm := GetBuildManifest()
	fmt.Printf("%s — %s\n", ProgramVersionString(), phase.FullName)
	fmt.Printf("Station: %s\n\n", StationVersionString())

	if StationID != "" {
		fmt.Println("Station (burned at build time):")
		fmt.Printf("  ID:       %s\n", bm.StationID)
		fmt.Printf("  Location: %s\n", bm.Location)
		fmt.Printf("  Operator: %s\n", bm.Operator)
		fmt.Printf("  Built:    %s\n", bm.BuildTime)
		fmt.Printf("  Phase:    %s\n", bm.Phase)
	} else {
		fmt.Println("Station: (NOT SET — binary built without station identity)")
	}

	fmt.Println()
	fmt.Println("Firmware (embedded):")
	fmt.Printf("  Version: %s\n", FwVersionString())
	if gv := GoldenFirmwareVersion(); gv != "" {
		fmt.Printf("  Golden:  v%s (from %s)\n", gv, goldenManifest.Source)
	}
	if bm.FWAppSHA256 != "" {
		fmt.Printf("  APP hex: sha256:%s\n", bm.FWAppSHA256[:16]+"...")
		fmt.Printf("  NET hex: sha256:%s\n", bm.FWNetSHA256[:16]+"...")
	} else {
		fmt.Println("  (hashes not set — dev build)")
	}
	if bm.NCSVersion != "" {
		fmt.Printf("  NCS SDK: %s\n", bm.NCSVersion)
	}

	fmt.Println()
	fmt.Println("Security:")
	if bm.PublicKey != "" {
		fmt.Printf("  Encryption: age (X25519)\n")
		pk := bm.PublicKey
		if len(pk) > 20 {
			pk = pk[:20] + "..."
		}
		fmt.Printf("  Public key: %s\n", pk)
	} else {
		fmt.Println("  Encryption: (no age key — results will NOT be encrypted)")
	}
	if UploadURL != "" {
		fmt.Printf("  Upload URL: %s\n", UploadURL)
	}
	if AuthToken != "" {
		fmt.Printf("  Auth token: %s...%s\n", AuthToken[:8], AuthToken[len(AuthToken)-4:])
	} else {
		fmt.Println("  Auth token: (not set — uploads will fail server auth)")
	}

	fmt.Println()
	fmt.Println("JSON:")
	j, _ := json.MarshalIndent(bm, "  ", "  ")
	fmt.Printf("  %s\n", string(j))
}

func PrintUsage() {
	phase := ActivePhase()
	sid := StationID
	if sid == "" {
		sid = "(NOT SET)"
	}

	devCmds := ""
	if !phase.StationOnly {
		devCmds = `  dump        Download firmware or source from AnandFactory platform
  patch       Submit code changes to platform (git format-patch + upload)
  releases    List available releases on platform
`
	}

	fmt.Printf(`%s %s — Omi CV1 %s
Station: %s | Phase: %s | Firmware: %s

Usage:
  %s <command> [options]

Commands:
  flash       Flash %s firmware to device via nrfjprog + J-Link
  run         Run %s tests over UART, encrypt + save to runs/
  all         Full pipeline: flash → run → encrypt → upload
  upload      Upload encrypted .age run to server
%s  describe    Show embedded contents, firmware versions, and checksums
  doctor      Check prerequisites (nrfjprog, J-Link, UART, server)
  ports       List available serial ports
  info        Show station identity, firmware hashes, security config
  version     Print version
  help        Print this help

Options (apply to flash, run, all):
  --uart <port>       UART device path (auto-detected if not set)
  --jlink <serial>    J-Link serial number (auto-detected if not set)
  --baud <rate>       UART baud rate (default: 230400)
  --dut-id <id>       Device under test identifier (default: DUT001)
  --board <name>      Board name for reports (default: "Omi CV1")
  --output <dir>      Output directory for runs (default: ./runs)

Options (run):
  --no-encrypt        Skip encryption (pipeline handles it separately)

Options (upload):
  --file <path>       Encrypted .age file (auto-detected if not set)
  --server <url>      Override server URL
  --token <token>     Override auth token

Prerequisites:
  - nrfjprog (for flash command): Nordic nRF Command Line Tools
    https://www.nordicsemi.com/Products/Development-tools/nRF-Command-Line-Tools

Station identity and firmware hashes are burned at build time.
All test results are encrypted with age — only the server can decrypt.
`, phase.BinaryName, Version, phase.FullName, sid, phase.Name, FwVersionString(),
		phase.BinaryName, phase.Name, phase.Name, devCmds)
}

func FwVersionStringForBinary() string {
	return strings.TrimPrefix(FwVersion, "v")
}
