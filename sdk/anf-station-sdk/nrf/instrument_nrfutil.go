package nrf

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	station "anf-station-sdk/station"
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

func (n *NrfutilProgrammer) Flash(images []string, opts station.FlashOpts) error {
	appHex := ""
	netHex := ""
	if len(images) > 0 {
		appHex = images[0]
	}
	if len(images) > 1 {
		netHex = images[1]
	}
	prog := station.ActiveProgram()
	fmt.Printf("=== Flash nRF5340 (%s firmware) via nrfutil ===\n", prog.Name)
	fmt.Printf("  J-Link:  %s\n", n.serial)
	fmt.Printf("  APP hex: %s\n", appHex)
	fmt.Printf("  NET hex: %s\n", netHex)
	fmt.Println()

	KillJLink()

	if opts.RecoverDebug {
		// nRF5340 ERASEALL clears both cores regardless of target.
		// Only recover APP core to avoid sequential ERASEALL destroying
		// the first recover's APPROTECT disable firmware.
		fmt.Println("Recovering CP_APPLICATION (clears both cores)...")
		if err := n.Recover("CP_APPLICATION"); err != nil {
			return fmt.Errorf("recover APPROTECT: %w", err)
		}
		fmt.Println("  CP_APPLICATION: OK (both cores erased)")
		time.Sleep(2 * time.Second)
	}

	hasNetHex := false
	if !opts.SkipNetCore {
		if info, err := os.Stat(netHex); err == nil && info.Size() > 0 {
			hasNetHex = true
		}
	} else {
		fmt.Println("  NET core: skipped (SkipNetCore)")
	}

	// Rule 1: always use ERASE_ALL (per-core erase). Never ERASE_CTRL_AP.
	eraseMode := "ERASE_ALL"
	if opts.PreserveState {
		eraseMode = "ERASE_RANGES_TOUCHED_BY_FIRMWARE"
		fmt.Println("  Using ERASE_RANGES_TOUCHED_BY_FIRMWARE (preserving UICR)")
	} else {
		fmt.Println("  Using ERASE_ALL (per-core erase)")
	}

	verifyMode := "VERIFY_READ"
	if opts.SkipVerify {
		verifyMode = "VERIFY_NONE"
		fmt.Println("  Verify: NONE (downstream tests validate)")
	}

	type flashTarget struct {
		label, hex, core, recoverAP string
	}
	targets := []flashTarget{
		{"APP", appHex, "Application", "CP_APPLICATION"},
	}
	if hasNetHex {
		targets = append(targets, flashTarget{"NET", netHex, "Network", "CP_NETWORK"})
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
			// 8MHz SWD: nrfutil-device 2.23.3 worker watchdog kills verify at default 2MHz (4s heartbeat timeout).
			// J-Link V9 reliable up to 8MHz; 10MHz causes verify mismatches.
			"--swd-clock-frequency", "8000",
			"--options", fmt.Sprintf("chip_erase_mode=%s,verify=%s", eraseMode, verifyMode),
		}

		out, err := RunNrfutil(args...)
		if err != nil {
			if strings.Contains(out, "Timed out") || strings.Contains(out, "Cannot connect") {
				fmt.Printf("  %s: probe timeout — recovering J-Link and retrying...\n", t.label)
				KillJLink()
				n.Recover(t.recoverAP)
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
			if strings.Contains(out, "ap-protection") || strings.Contains(out, "NotAvailableBecauseProtection") || strings.Contains(out, "Memory access error") || strings.Contains(out, "memory protection") {
				fmt.Printf("  %s: protection blocks flash — recovering %s and retrying...\n", t.label, t.recoverAP)
				KillJLink()
				if recErr := n.Recover(t.recoverAP); recErr != nil {
					return fmt.Errorf("flash %s (protection recover %s): %w", t.label, t.recoverAP, recErr)
				}
				time.Sleep(2 * time.Second)
				out, err = RunNrfutil(args...)
				if err != nil {
					return fmt.Errorf("flash %s (after protection recover): %w\nOutput: %s", t.label, err, out)
				}
				fmt.Printf("  %s: OK (after protection recover)\n", t.label)
				KillJLink()
				continue
			}
			if strings.Contains(out, "memory did not") || strings.Contains(out, "verify failed") {
				fmt.Printf("  %s: verify mismatch — recovering and retrying...\n", t.label)
				KillJLink()
				n.Recover(t.recoverAP)
				KillJLink()
				time.Sleep(2 * time.Second)
				out, err = RunNrfutil(args...)
				if err != nil {
					return fmt.Errorf("flash %s (after verify recover): %w\nOutput: %s", t.label, err, out)
				}
				fmt.Printf("  %s: Verified OK (after verify recover)\n", t.label)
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

	toggleBluetooth()

	fmt.Println("\n=== Flash complete ===")
	return nil
}

func (n *NrfutilProgrammer) Recover(coproc string) error {
	core := nrfutilCore(coproc)
	KillJLink()
	out, err := RunNrfutil("device", "recover", "--serial-number", n.serial, "--core", core, "--swd-clock-frequency", "8000")
	if err != nil {
		// nrfutil recover fails on J-Link V9 due to in-process USB state corruption.
		// nrfjprog uses a worker process that releases USB handles on exit.
		fmt.Printf("  nrfutil recover failed, trying nrfjprog fallback...\n")
		KillJLink()
		nrfjprogCore := coproc
		if coproc == "CP_APPLICATION" || coproc == "Application" {
			nrfjprogCore = ""
		}
		var args []string
		args = append(args, "--recover", "-s", n.serial)
		if nrfjprogCore == "CP_NETWORK" || nrfjprogCore == "Network" {
			args = append(args, "--coprocessor", "CP_NETWORK")
		}
		cmd := exec.Command("nrfjprog", args...)
		fbOut, fbErr := cmd.CombinedOutput()
		KillJLink()
		if fbErr != nil {
			return fmt.Errorf("recover %s: nrfutil: %w, nrfjprog: %v\nOutput: %s\n%s", core, err, fbErr, out, string(fbOut))
		}
		time.Sleep(1 * time.Second)
		fmt.Printf("  %s: recovered via nrfjprog fallback\n", core)
		return nil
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

func (n *NrfutilProgrammer) ReadMemory(addr uint32, size int) ([]byte, error) {
	out, err := RunNrfutil("device", "read",
		"--address", fmt.Sprintf("0x%08X", addr),
		"--bytes", fmt.Sprintf("%d", size),
		"--direct",
		"--serial-number", n.serial,
		"--json")
	if err != nil {
		return nil, fmt.Errorf("nrfutil read 0x%08X: %w\nOutput: %s", addr, err, out)
	}
	return parseNrfutilReadOutput(out), nil
}

func (n *NrfutilProgrammer) WriteMemory(addr uint32, val uint32) error {
	args := []string{"device", "write",
		"--address", fmt.Sprintf("0x%08X", addr),
		"--value", fmt.Sprintf("0x%08X", val),
		"--serial-number", n.serial}
	// Peripheral registers (>= 0x40000000) need --direct; UICR/flash need NVMC setup
	if addr >= 0x40000000 {
		args = append(args, "--direct")
	}
	out, err := RunNrfutil(args...)
	if err != nil {
		return fmt.Errorf("nrfutil write 0x%08X: %w\nOutput: %s", addr, err, out)
	}
	return nil
}

func parseNrfutilReadOutput(out string) []byte {
	type memBlock struct {
		Values []byte `json:"values"`
	}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if !strings.Contains(line, "memoryData") {
			continue
		}
		// task_end: {"data":{"data":{"memoryData":[...]}}}
		var taskEnd struct {
			Data struct {
				Data struct {
					MemoryData []memBlock `json:"memoryData"`
				} `json:"data"`
			} `json:"data"`
		}
		if json.Unmarshal([]byte(line), &taskEnd) == nil && len(taskEnd.Data.Data.MemoryData) > 0 {
			return taskEnd.Data.Data.MemoryData[0].Values
		}
		// info: {"data":{"devices":[{"memoryData":[...]}]}}
		var info struct {
			Data struct {
				Devices []struct {
					MemoryData []memBlock `json:"memoryData"`
				} `json:"devices"`
			} `json:"data"`
		}
		if json.Unmarshal([]byte(line), &info) == nil && len(info.Data.Devices) > 0 && len(info.Data.Devices[0].MemoryData) > 0 {
			return info.Data.Devices[0].MemoryData[0].Values
		}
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
