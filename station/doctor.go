package station

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func CmdDoctor() {
	phase := ActivePhase()
	fmt.Printf("=== %s doctor (%s) ===\n\n", phase.BinaryName, phase.FullName)

	pass, warn, fail := 0, 0, 0

	check := func(name string, fn func() (string, int)) {
		detail, status := fn()
		switch status {
		case 0:
			fmt.Printf("  [OK]   %s — %s\n", name, detail)
			pass++
		case 1:
			fmt.Printf("  [WARN] %s — %s\n", name, detail)
			warn++
		case 2:
			fmt.Printf("  [FAIL] %s — %s\n", name, detail)
			fail++
		case 3:
			fmt.Printf("  [ — ]  %s — %s\n", name, detail)
		}
	}

	check("Station identity", func() (string, int) {
		if StationID == "" {
			return "not set — build with STATION_ID=...", 2
		}
		return fmt.Sprintf("%s (%s)", StationID, StationLocation), 0
	})

	check("Build mode", func() (string, int) {
		if IsPlatformMode() {
			return "platform", 0
		}
		return "local (dev)", 0
	})

	check("Program ID", func() (string, int) {
		if ANFProgramID == "" {
			if IsPlatformMode() {
				return "not set — build with ANF_PROGRAM_ID=<uuid>", 2
			}
			return "local mode (not required)", 3
		}
		return ANFProgramID, 0
	})

	check("Encryption key", func() (string, int) {
		if ANFPublicKey == "" {
			if IsPlatformMode() {
				return "not set — results will NOT be encrypted", 2
			}
			return "local mode (platform builds encrypt automatically)", 3
		}
		return fmt.Sprintf("age X25519 (%s...)", ANFPublicKey[:20]), 0
	})

	check("Auth token", func() (string, int) {
		if ANFToken == "" {
			if IsPlatformMode() {
				return "not set — uploads will be rejected", 2
			}
			return "local mode (platform builds include auth)", 3
		}
		return fmt.Sprintf("%s...%s", ANFToken[:8], ANFToken[len(ANFToken)-4:]), 0
	})

	check("Version", func() (string, int) {
		v := VersionString()
		if Version == "" {
			return fmt.Sprintf("%s (no version tag — dev build)", v), 1
		}
		return v, 0
	})

	check("Binary checksum", func() (string, int) {
		exe, err := os.Executable()
		if err != nil {
			return fmt.Sprintf("cannot find own binary: %v", err), 1
		}
		exe, err = filepath.EvalSymlinks(exe)
		if err != nil {
			return fmt.Sprintf("cannot resolve path: %v", err), 1
		}
		data, err := os.ReadFile(exe)
		if err != nil {
			return fmt.Sprintf("cannot read binary: %v", err), 1
		}
		hash := fmt.Sprintf("%x", sha256.Sum256(data))
		return fmt.Sprintf("sha256:%s (%s)", hash, filepath.Base(exe)), 0
	})

	check("Firmware integrity", func() (string, int) {
		if AppHash == "" {
			return "no hashes embedded (dev build — skipping verification)", 1
		}
		if err := VerifyEmbeddedAssets(); err != nil {
			return fmt.Sprintf("MISMATCH — %v", err), 2
		}
		return fmt.Sprintf("APP sha256:%s… NET sha256:%s… — verified", AppHash[:16], NetHash[:16]), 0
	})

	check("Vision (calibrate)", func() (string, int) {
		if Platform() != nil {
			return "platform API ready — calibrate uses server-side detection", 0
		}
		return "no platform token — calibrate requires ANF_TOKEN", 1
	})

	check("nrfjprog", func() (string, int) {
		path, err := exec.LookPath("nrfjprog")
		if err != nil {
			return "NOT FOUND — install Nordic nRF Command Line Tools\n" +
				"         https://www.nordicsemi.com/Products/Development-tools/nRF-Command-Line-Tools", 2
		}
		out, err := exec.Command("nrfjprog", "--version").Output()
		if err != nil {
			return fmt.Sprintf("found at %s but --version failed", path), 1
		}
		ver := strings.TrimSpace(strings.Split(string(out), "\n")[0])
		return ver, 0
	})

	check("J-Link probe", func() (string, int) {
		if _, err := exec.LookPath("nrfjprog"); err != nil {
			return "skipped (nrfjprog not installed)", 1
		}
		out, err := exec.Command("nrfjprog", "--ids").Output()
		if err != nil {
			return "nrfjprog --ids failed — is J-Link driver installed?", 2
		}
		var probes []string
		for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			line = strings.TrimSpace(line)
			if line != "" {
				probes = append(probes, line)
			}
		}
		if len(probes) == 0 {
			return "no probes detected — is the USB cable connected?", 2
		}
		if len(probes) == 1 {
			return fmt.Sprintf("S/N %s", probes[0]), 0
		}
		return fmt.Sprintf("%d probes: %s — specify one with --jlink <serial>", len(probes), strings.Join(probes, ", ")), 1
	})

	check("UART port", func() (string, int) {
		probes, err := ListJLinksWithPorts()
		if err == nil && len(probes) == 1 {
			return fmt.Sprintf("%s (via J-Link %s)", probes[0].UARTPort, probes[0].Serial), 0
		}
		port, err := AutoDetectUART()
		if err != nil {
			return fmt.Sprintf("auto-detect failed: %v", err), 2
		}
		return fmt.Sprintf("%s (auto-detected)", port), 0
	})

	check("Platform connectivity", func() (string, int) {
		if !IsPlatformMode() {
			return "local mode (no server needed)", 3
		}
		c := Platform()
		if c == nil {
			return "SDK client not initialized", 2
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		id, err := c.WhoAmI(ctx)
		if err != nil {
			return fmt.Sprintf("cannot reach platform: %v", err), 2
		}
		return fmt.Sprintf("%s (%s)", id.OrgName, id.TokenType), 0
	})

	check("Platform AI (transcription)", func() (string, int) {
		c := Platform()
		if c == nil {
			if IsPlatformMode() {
				return "SDK client not initialized", 2
			}
			return "no ANF_TOKEN — transcription will be skipped (set ANF_TOKEN env to enable)", 1
		}
		provider := ANFSTTProvider
		if provider == "" {
			provider = os.Getenv("ANF_STT_PROVIDER")
		}
		if provider == "" {
			return "no STT provider configured", 1
		}
		return fmt.Sprintf("provider %s...%s", provider[:8], provider[len(provider)-4:]), 0
	})

	fmt.Printf("\n  %d passed, %d warnings, %d failed\n", pass, warn, fail)
	if fail > 0 {
		fmt.Println("\n  Fix FAIL items before running tests.")
	} else if warn > 0 {
		fmt.Println("\n  Ready to run (warnings are non-blocking).")
	} else {
		fmt.Println("\n  All checks passed — ready to test!")
	}

	// Instrument explorer
	detected := DetectAllInstruments()
	PrintDetectedInstruments(detected)

	// Capabilities readiness
	if info := getPhaseInfo(); info != nil {
		printCapabilitiesReadiness(info.Capabilities, detected)
	}
}

func printCapabilitiesReadiness(caps Capabilities, det DetectedInstruments) {
	type capCheck struct {
		name string
		req  Requirement
		h    InstrumentHealth
	}
	checks := []capCheck{
		{"Programmer", caps.Programmer, det.Programmer},
		{"DUT ID", caps.DUTIdentifier, det.Programmer},
		{"UART", caps.UART, det.UART},
		{"BLE", caps.BLE, det.BLE},
		{"Speaker", caps.AudioOutput, det.Speaker},
		{"Camera", caps.Camera, det.Camera},
	}

	var missing []string
	var optional []string
	ready := true
	for _, c := range checks {
		if c.req == Required && !c.h.OK {
			missing = append(missing, c.name)
			ready = false
		}
		if c.req == Optional && !c.h.OK {
			optional = append(optional, c.name)
		}
	}

	fmt.Println("\nReadiness:")
	if ready && len(missing) == 0 {
		fmt.Println("  All required instruments detected — ready to run.")
	} else {
		fmt.Println("  BLOCKED — missing required instruments:")
		for _, m := range missing {
			fmt.Printf("    ✗ %s\n", m)
		}
	}
	if len(optional) > 0 {
		fmt.Println("  Optional (not detected):")
		for _, o := range optional {
			fmt.Printf("    ○ %s\n", o)
		}
	}
}
