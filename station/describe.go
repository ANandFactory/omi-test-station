package station

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
)

func CmdDescribe() {
	phase := ActivePhase()
	fmt.Printf("=== %s describe ===\n\n", phase.BinaryName)

	fmt.Println("Binary:")
	fmt.Printf("  Program:  %s\n", ProgramVersionString())
	fmt.Printf("  Station:  %s\n", StationVersionString())
	if exe, err := os.Executable(); err == nil {
		if exe, err = filepath.EvalSymlinks(exe); err == nil {
			if data, err := os.ReadFile(exe); err == nil {
				hash := fmt.Sprintf("%x", sha256.Sum256(data))
				fmt.Printf("  SHA256:   %s\n", hash)
				fmt.Printf("  Size:     %.1f KB\n", float64(len(data))/1024)
			}
		}
	}
	if BuildTime != "" {
		fmt.Printf("  Built:    %s\n", BuildTime)
	}
	if GitSHA != "" {
		fmt.Printf("  Git SHA:  %s\n", GitSHA)
	}

	fmt.Println("\nEmbedded Firmware:")
	fmt.Printf("  Version:  %s\n", FwVersionString())
	if NcsVersion != "" {
		fmt.Printf("  NCS SDK:  %s\n", NcsVersion)
	}

	app := AppHex()
	net := NetHex()
	if len(app) > 0 {
		appHash := fmt.Sprintf("%x", sha256.Sum256(app))
		fmt.Printf("  APP hex:  merged.hex (%d bytes, sha256:%s)\n", len(app), appHash)
	} else if HashAppHex != "" {
		fmt.Printf("  APP hex:  sha256:%s (firmware in embed.FS)\n", HashAppHex)
	} else {
		fmt.Println("  APP hex:  (not embedded)")
	}
	if len(net) > 0 {
		netHash := fmt.Sprintf("%x", sha256.Sum256(net))
		fmt.Printf("  NET hex:  merged_CPUNET.hex (%d bytes, sha256:%s)\n", len(net), netHash)
	} else if HashNetHex != "" {
		fmt.Printf("  NET hex:  sha256:%s (firmware in embed.FS)\n", HashNetHex)
	} else {
		fmt.Println("  NET hex:  (not embedded)")
	}

	if gv := GoldenFirmwareVersion(); gv != "" {
		fmt.Println("\nGolden Firmware:")
		fmt.Printf("  Version:  v%s\n", gv)
		fmt.Printf("  Source:   %s\n", goldenManifest.Source)
		fmt.Printf("  APP hex:  %s (sha256:%s)\n", goldenManifest.AppHex.File, goldenManifest.AppHex.SHA256)
		fmt.Printf("  NET hex:  %s (sha256:%s)\n", goldenManifest.NetHex.File, goldenManifest.NetHex.SHA256)
	}

	fmt.Println("\nPlatform Identity:")
	if ProgramID != "" {
		fmt.Printf("  Program ID:  %s\n", ProgramID)
	} else {
		fmt.Println("  Program ID:  (not set)")
	}
	if ReleaseID != "" {
		fmt.Printf("  Release ID:  %s\n", ReleaseID)
	}
	if StationID != "" {
		fmt.Printf("  Station ID:  %s (%s)\n", StationID, StationLocation)
	} else {
		fmt.Println("  Station ID:  (not set)")
	}

	fmt.Println("\nIntegrity:")
	if HashAppHex == "" {
		fmt.Println("  No hashes embedded (dev build — cannot verify)")
	} else if err := VerifyEmbeddedAssets(); err != nil {
		fmt.Printf("  FAILED — %v\n", err)
	} else {
		fmt.Println("  All embedded assets verified OK")
	}
}
