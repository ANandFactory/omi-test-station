package station

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
)

func CmdDescribe() {
	phase := ActivePhase()
	fmt.Printf("=== %s describe ===\n\n", phase.BinaryName)

	// Build
	fmt.Println("Build:")
	fmt.Printf("  Program:   %s\n", ProgramVersionString())
	fmt.Printf("  Station:   %s\n", StationVersionString())
	if GitSHA != "" {
		fmt.Printf("  Git SHA:   %s\n", GitSHA)
	}
	fmt.Printf("  Go:        %s\n", runtime.Version())
	fmt.Printf("  OS/Arch:   %s/%s\n", runtime.GOOS, runtime.GOARCH)
	if bi, ok := debug.ReadBuildInfo(); ok {
		for _, s := range bi.Settings {
			if s.Key == "vcs.time" && s.Value != "" {
				fmt.Printf("  Built:     %s\n", s.Value)
				break
			}
		}
	}
	if exe, err := os.Executable(); err == nil {
		if exe, err = filepath.EvalSymlinks(exe); err == nil {
			if data, err := os.ReadFile(exe); err == nil {
				hash := fmt.Sprintf("%x", sha256.Sum256(data))
				fmt.Printf("  SHA256:    %s\n", hash)
				fmt.Printf("  Size:      %.1f KB\n", float64(len(data))/1024)
			}
		}
	}

	// Mode
	fmt.Println("\nPlatform:")
	fmt.Printf("  Mode:        %s\n", FirstNonEmpty(BuildMode, "local"))
	if ANFProductName != "" {
		fmt.Printf("  Product:     %s\n", ANFProductName)
	}
	if ANFRevisionName != "" {
		fmt.Printf("  Revision:    %s\n", ANFRevisionName)
	}
	if ANFProgramName != "" {
		fmt.Printf("  Program:     %s\n", ANFProgramName)
	}
	if ANFProgramID != "" {
		fmt.Printf("  Program ID:  %s\n", ANFProgramID)
	}
	if ANFProgramVersion != "" {
		fmt.Printf("  Version:     %s\n", ANFProgramVersion)
	}
	if ANFProgramReleaseID != "" {
		fmt.Printf("  Release ID:  %s\n", ANFProgramReleaseID)
	}
	if StationID != "" {
		fmt.Printf("  Station:     %s\n", StationID)
	}
	if BoardRev != "" {
		fmt.Printf("  Board Rev:   %s\n", BoardRev)
	}
	if StationLocation != "" {
		fmt.Printf("  Location:    %s\n", StationLocation)
	}
	if StationOperator != "" {
		fmt.Printf("  Operator:    %s\n", StationOperator)
	}
	if ANFBuildTime != "" {
		fmt.Printf("  Built:       %s\n", ANFBuildTime)
	}
	if IsPlatformMode() {
		if ANFPublicKey != "" {
			fmt.Printf("  Encryption:  age X25519 (%s...)\n", ANFPublicKey[:20])
		} else {
			fmt.Printf("  Encryption:  NOT CONFIGURED\n")
		}
		if ANFToken != "" {
			fmt.Printf("  Auth:        %s...%s\n", ANFToken[:8], ANFToken[len(ANFToken)-4:])
		} else {
			fmt.Printf("  Auth:        NOT CONFIGURED\n")
		}
		if ANFUploadURL != "" {
			fmt.Printf("  Upload URL:  %s\n", ANFUploadURL)
		}
	}

	// Firmware
	fmt.Println("\nFirmware:")
	app := AppHex()
	net := NetHex()
	if len(app) > 0 {
		appHash := fmt.Sprintf("%x", sha256.Sum256(app))
		fmt.Printf("  APP hex:  %d bytes (sha256:%s)\n", len(app), appHash)
	} else if AppHash != "" {
		fmt.Printf("  APP hex:  sha256:%s (embed.FS)\n", AppHash)
	} else {
		fmt.Println("  APP hex:  (not embedded)")
	}
	if len(net) > 0 {
		netHash := fmt.Sprintf("%x", sha256.Sum256(net))
		fmt.Printf("  NET hex:  %d bytes (sha256:%s)\n", len(net), netHash)
	} else if NetHash != "" {
		fmt.Printf("  NET hex:  sha256:%s (embed.FS)\n", NetHash)
	} else {
		fmt.Println("  NET hex:  (not embedded)")
	}
	if gv := GoldenFirmwareVersion(); gv != "" {
		fmt.Printf("  Golden:   v%s (%s)\n", gv, goldenManifest.Source)
		fmt.Printf("    APP:    %s (sha256:%s)\n", goldenManifest.AppHex.File, goldenManifest.AppHex.SHA256[:16]+"…")
		fmt.Printf("    NET:    %s (sha256:%s)\n", goldenManifest.NetHex.File, goldenManifest.NetHex.SHA256[:16]+"…")
	}

	// Companion app
	if CompanionAPKSize() > 0 {
		fmt.Println("\nCompanion App:")
		fmt.Printf("  Package:  %s\n", CompanionPackage)
		if CompanionVersion != "" {
			fmt.Printf("  Version:  %s\n", CompanionVersion)
		}
		fmt.Printf("  Size:     %.1f KB\n", float64(CompanionAPKSize())/1024)
	}

	// Capabilities
	info := GetPhaseInfo()
	if info != nil {
		fmt.Println("\nCapabilities:")
		printCap("Programmer", info.Capabilities.Programmer)
		printCap("DUT ID", info.Capabilities.DUTIdentifier)
		printCap("UART", info.Capabilities.UART)
		printCap("BLE", info.Capabilities.BLE)
		printCap("Speaker", info.Capabilities.AudioOutput)
		printCap("Camera", info.Capabilities.Camera)
		printCap("Power", info.Capabilities.PowerProfiler)
	}

	// Integrity
	fmt.Println("\nIntegrity:")
	if AppHash == "" {
		fmt.Println("  No hashes embedded (dev build)")
	} else if err := VerifyEmbeddedAssets(); err != nil {
		fmt.Printf("  FAILED -- %v\n", err)
	} else {
		fmt.Println("  All embedded assets verified OK")
	}
}

func printCap(name string, req Requirement) {
	label := "--"
	switch req {
	case Required:
		label = "REQUIRED"
	case Optional:
		label = "optional"
	case NotNeeded:
		return
	}
	fmt.Printf("  %-12s %s\n", name, label)
}

func GetPhaseInfo() *PhaseInfo {
	if registeredPhase == nil {
		return nil
	}
	info := registeredPhase.Info()
	if len(registeredPhases) > 1 {
		info.Capabilities = mergedCapabilities()
	}
	return &info
}

var registeredPhase Phase
var registeredPhases []Phase

func GetRegisteredPhases() []Phase { return registeredPhases }

func RegisterPhaseForDescribe(p Phase) {
	registeredPhase = p
	registeredPhases = []Phase{p}
}

func RegisterAllPhasesForDescribe(phases []Phase) {
	if len(phases) > 0 {
		registeredPhase = phases[0]
	}
	registeredPhases = phases
}

func mergedCapabilities() Capabilities {
	var merged Capabilities
	for _, p := range registeredPhases {
		c := p.Info().Capabilities
		merged.Programmer = maxReq(merged.Programmer, c.Programmer)
		merged.DUTIdentifier = maxReq(merged.DUTIdentifier, c.DUTIdentifier)
		merged.UART = maxReq(merged.UART, c.UART)
		merged.BLE = maxReq(merged.BLE, c.BLE)
		merged.Camera = maxReq(merged.Camera, c.Camera)
		merged.AudioOutput = maxReq(merged.AudioOutput, c.AudioOutput)
		merged.PowerProfiler = maxReq(merged.PowerProfiler, c.PowerProfiler)
	}
	return merged
}

func maxReq(a, b Requirement) Requirement {
	if a > b {
		return a
	}
	return b
}
