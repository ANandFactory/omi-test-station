package station

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// NrfutilProgrammer implements Programmer using nrfutil v9 + J-Link probe.
// Uses ERASE_ALL (per-core erase). See docs/flash-erase-rules.md.
type NrfutilProgrammer struct {
	serial string
	open   bool
}

func NewNrfutilProgrammer(serial string) *NrfutilProgrammer {
	return &NrfutilProgrammer{serial: serial}
}

func (n *NrfutilProgrammer) Name() string { return "nrfutil:" + n.serial }

func (n *NrfutilProgrammer) Open(ctx context.Context) error {
	if n.open {
		return nil
	}
	if err := CheckNrfutil(); err != nil {
		return err
	}
	if n.serial == "" {
		detected, err := DetectJLink()
		if err != nil {
			return fmt.Errorf("no J-Link specified and auto-detect failed: %w", err)
		}
		n.serial = detected
	}
	n.open = true
	return nil
}

func (n *NrfutilProgrammer) Close() error {
	if !n.open {
		return nil
	}
	KillJLink()
	n.open = false
	return nil
}

func (n *NrfutilProgrammer) IsOpen() bool { return n.open }

func (n *NrfutilProgrammer) ProbeSerial() string { return n.serial }

func (n *NrfutilProgrammer) Flash(appHex, netHex string, opts FlashOpts) error {
	phase := ActivePhase()
	fmt.Printf("=== Flash nRF5340 (%s firmware) via nrfutil ===\n", phase.Name)
	fmt.Printf("  J-Link:  %s\n", n.serial)
	fmt.Printf("  APP hex: %s\n", appHex)
	fmt.Printf("  NET hex: %s\n", netHex)
	fmt.Println()

	KillJLink()

	// Rule 2: recover before flash when APPROTECT is active (see docs/flash-erase-rules.md)
	if opts.RecoverAPPROTECT {
		fmt.Println("  Recovering device (unlocking APPROTECT)...")
		if err := n.Recover("CP_APPLICATION"); err != nil {
			return fmt.Errorf("recover APPROTECT: %w", err)
		}
		time.Sleep(2 * time.Second)
	}

	hasNetHex := false
	if info, err := os.Stat(netHex); err == nil && info.Size() > 0 {
		hasNetHex = true
	}

	// Rule 1: always use ERASE_ALL (per-core erase). Never ERASE_CTRL_AP.
	eraseMode := "ERASE_ALL"
	if opts.PreserveUICR {
		eraseMode = "ERASE_RANGES_TOUCHED_BY_FIRMWARE"
		fmt.Println("  Using ERASE_RANGES_TOUCHED_BY_FIRMWARE (preserving UICR)")
	} else {
		fmt.Println("  Using ERASE_ALL (per-core erase)")
	}

	type flashTarget struct {
		label, hex, core string
	}
	targets := []flashTarget{
		{"APP", appHex, "Application"},
	}
	if hasNetHex {
		targets = append(targets, flashTarget{"NET", netHex, "Network"})
	} else {
		fmt.Println("  NET hex: empty — skipping network core flash")
	}

	for _, t := range targets {
		fmt.Printf("Flashing %s core...\n", t.label)
		args := []string{
			"device", "program",
			"--firmware", t.hex,
			"--serial-number", n.serial,
			"--core", t.core,
			"--options", fmt.Sprintf("chip_erase_mode=%s,verify=VERIFY_READ", eraseMode),
		}

		out, err := RunNrfutil(args...)
		if err != nil {
			if strings.Contains(out, "Timed out") || strings.Contains(out, "Cannot connect") {
				fmt.Printf("  %s: probe timeout — recovering J-Link and retrying...\n", t.label)
				KillJLink()
				RunNrfjprog("--recover", "-f", "NRF53", "--coprocessor", "CP_APPLICATION", "--snr", n.serial)
				KillJLink()
				time.Sleep(2 * time.Second)
				out, err = RunNrfutil(args...)
				if err != nil {
					return fmt.Errorf("flash %s (after recover): %w\nOutput: %s", t.label, err, out)
				}
				fmt.Printf("  %s: Verified OK (after probe recover)\n", t.label)
				KillJLink()
				continue
			}
			if strings.Contains(out, "ap-protection") {
				fmt.Printf("  %s: APPROTECT blocks flash — recovering and retrying...\n", t.label)
				KillJLink()
				if recErr := n.Recover("CP_APPLICATION"); recErr != nil {
					return fmt.Errorf("flash %s (APPROTECT recover): %w", t.label, recErr)
				}
				time.Sleep(2 * time.Second)
				out, err = RunNrfutil(args...)
				if err != nil {
					return fmt.Errorf("flash %s (after APPROTECT recover): %w\nOutput: %s", t.label, err, out)
				}
				fmt.Printf("  %s: Verified OK (after APPROTECT recover)\n", t.label)
				KillJLink()
				continue
			}
			return fmt.Errorf("flash %s: %w\nOutput: %s", t.label, err, out)
		}
		fmt.Printf("  %s: Verified OK\n", t.label)
		KillJLink()
	}

	fmt.Println("Resetting device...")
	RunNrfutil("device", "reset", "--serial-number", n.serial)
	KillJLink()

	if runtime.GOOS == "darwin" {
		toggleBluetooth()
	}

	fmt.Println("\n=== Flash complete ===")
	return nil
}

func (n *NrfutilProgrammer) Recover(coproc string) error {
	core := nrfutilCore(coproc)
	out, err := RunNrfutil("device", "recover", "--serial-number", n.serial, "--core", core)
	if err != nil {
		return fmt.Errorf("recover %s: %w\nOutput: %s", core, err, out)
	}
	KillJLink()
	return nil
}

func (n *NrfutilProgrammer) Reset() error {
	_, err := RunNrfutil("device", "reset", "--serial-number", n.serial)
	KillJLink()
	return err
}

func (n *NrfutilProgrammer) Verify(hexPath, coproc string) error {
	core := nrfutilCore(coproc)
	args := []string{
		"device", "program",
		"--firmware", hexPath,
		"--serial-number", n.serial,
		"--core", core,
		"--options", "chip_erase_mode=ERASE_NONE,verify=VERIFY_READ",
	}
	out, err := RunNrfutil(args...)
	if err != nil {
		return fmt.Errorf("verify %s: %w\nOutput: %s", core, err, out)
	}
	KillJLink()
	return nil
}

// ReadMemory and WriteMemory fall back to nrfjprog — nrfutil doesn't support memrd/memwr.
func (n *NrfutilProgrammer) ReadMemory(addr uint32, size int) ([]byte, error) {
	out, err := RunNrfjprog("--memrd", fmt.Sprintf("0x%08X", addr), "--n", fmt.Sprintf("%d", size), "-f", "NRF53", "--snr", n.serial)
	KillJLink()
	if err != nil {
		return nil, fmt.Errorf("memrd 0x%08X: %w", addr, err)
	}
	return parseMemrdOutput(out), nil
}

func (n *NrfutilProgrammer) WriteMemory(addr uint32, val uint32) error {
	out, err := RunNrfjprog("--memwr", fmt.Sprintf("0x%08X", addr), "--val", fmt.Sprintf("0x%08X", val), "-f", "NRF53", "--snr", n.serial)
	KillJLink()
	if err != nil {
		return fmt.Errorf("memwr 0x%08X: %w\nOutput: %s", addr, err, out)
	}
	return nil
}

func CheckNrfutil() error {
	_, err := exec.LookPath("nrfutil")
	if err != nil {
		return fmt.Errorf("nrfutil not found in PATH\n\n" +
			"Install nrfutil v9:\n" +
			"  brew install --cask nrfutil && nrfutil install device\n\n" +
			"After installing, ensure 'nrfutil' is in your PATH")
	}
	return nil
}

func RunNrfutil(args ...string) (string, error) {
	ctx := exec.Command("nrfutil", args...)
	out, err := ctx.CombinedOutput()
	return string(out), err
}

// nrfutilCore maps nrfjprog coprocessor names to nrfutil core names.
func nrfutilCore(coproc string) string {
	switch coproc {
	case "CP_APPLICATION":
		return "Application"
	case "CP_NETWORK":
		return "Network"
	default:
		return coproc
	}
}

// nrfutilWaitReady waits for the J-Link to be ready after a nrfutil operation.
func nrfutilWaitReady() {
	time.Sleep(500 * time.Millisecond)
}
