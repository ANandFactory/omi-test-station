package station

import (
	"crypto/sha256"
	"fmt"
	"net/http"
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
		}
	}

	check("Station identity", func() (string, int) {
		if StationID == "" {
			return "not set — build with STATION_ID=...", 2
		}
		return fmt.Sprintf("%s (%s)", StationID, StationLocation), 0
	})

	check("Program ID", func() (string, int) {
		if ProgramID == "" {
			return "not set — build with PROGRAM_ID=<uuid>", 2
		}
		return ProgramID, 0
	})

	check("Encryption key", func() (string, int) {
		if AgePublicKey == "" {
			return "not set — results will NOT be encrypted (dev build)", 2
		}
		return fmt.Sprintf("age X25519 (%s...)", AgePublicKey[:20]), 0
	})

	check("Upload URL", func() (string, int) {
		if UploadURL == "" {
			return "not set — results won't upload", 2
		}
		return UploadURL, 0
	})

	check("Auth token", func() (string, int) {
		if AuthToken == "" {
			return "not set — uploads will be rejected", 2
		}
		return fmt.Sprintf("%s...%s", AuthToken[:8], AuthToken[len(AuthToken)-4:]), 0
	})

	check("Firmware version", func() (string, int) {
		v := FwVersionString()
		if FwVersion == "" {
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
		if HashAppHex == "" {
			return "no hashes embedded (dev build — skipping verification)", 1
		}
		if err := VerifyEmbeddedAssets(); err != nil {
			return fmt.Sprintf("MISMATCH — %v", err), 2
		}
		return fmt.Sprintf("APP sha256:%s… NET sha256:%s… — verified", HashAppHex[:16], HashNetHex[:16]), 0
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
		return fmt.Sprintf("%d probes: %s — set [device] jlink in config.toml", len(probes), strings.Join(probes, ", ")), 1
	})

	check("UART port", func() (string, int) {
		cfg := LoadConfig("config.toml")
		if cfg.JLink != "" {
			port, err := ResolveJLinkUART(cfg.JLink)
			if err != nil {
				return fmt.Sprintf("J-Link %s configured but UART not found: %v", cfg.JLink, err), 2
			}
			return fmt.Sprintf("%s (via J-Link %s)", port, cfg.JLink), 0
		}
		if cfg.UART != "" {
			if _, err := os.Stat(cfg.UART); err != nil {
				return fmt.Sprintf("%s (from config.toml) — device not found", cfg.UART), 2
			}
			return fmt.Sprintf("%s (from config.toml)", cfg.UART), 0
		}
		port, err := AutoDetectUART()
		if err != nil {
			return fmt.Sprintf("auto-detect failed: %v", err), 2
		}
		return fmt.Sprintf("%s (auto-detected)", port), 0
	})

	check("Config file", func() (string, int) {
		cfg := LoadConfig("config.toml")
		if _, err := os.Stat("config.toml"); err != nil {
			return "not found (optional — using defaults + flags)", 1
		}
		parts := []string{}
		if cfg.JLink != "" {
			parts = append(parts, "jlink="+cfg.JLink)
		}
		if cfg.UART != "" {
			parts = append(parts, "uart="+cfg.UART)
		}
		if len(parts) == 0 {
			parts = append(parts, "empty")
		}
		return fmt.Sprintf("config.toml (%s)", strings.Join(parts, ", ")), 0
	})

	check("Server connectivity", func() (string, int) {
		if UploadURL == "" {
			return "skipped (no upload URL)", 1
		}
		client := &http.Client{Timeout: 10 * time.Second}
		base := strings.TrimSuffix(UploadURL, "/upload")
		base = strings.TrimSuffix(base, "/api/v1")
		resp, err := client.Get(base + "/health")
		if err != nil {
			return fmt.Sprintf("cannot reach server: %v", err), 2
		}
		resp.Body.Close()
		if resp.StatusCode == 200 {
			return "platform.anandfactory.com reachable", 0
		}
		return fmt.Sprintf("server returned %d", resp.StatusCode), 1
	})

	fmt.Printf("\n  %d passed, %d warnings, %d failed\n", pass, warn, fail)
	if fail > 0 {
		fmt.Println("\n  Fix FAIL items before running tests.")
	} else if warn > 0 {
		fmt.Println("\n  Ready to run (warnings are non-blocking).")
	} else {
		fmt.Println("\n  All checks passed — ready to test!")
	}
}
