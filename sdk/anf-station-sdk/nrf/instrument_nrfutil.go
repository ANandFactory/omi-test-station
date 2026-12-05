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
		fmt.Println("Recovering CP_APPLICATION...")
		if err := n.Recover("CP_APPLICATION"); err != nil {
			return fmt.Errorf("recover APPROTECT: %w", err)
		}
		fmt.Println("  CP_APPLICATION: OK")
		fmt.Println("Recovering CP_NETWORK...")
		if err := n.Recover("CP_NETWORK"); err != nil {
			fmt.Printf("  CP_NETWORK: %v (continuing)\n", err)
		} else {
			fmt.Println("  CP_NETWORK: OK")
		}
		time.Sleep(2 * time.Second)
	}

	hasNetHex := false
	if info, err := os.Stat(netHex); err == nil && info.Size() > 0 {
		hasNetHex = true
	}

	// Rule 1: always use ERASE_ALL (per-core erase). Never ERASE_CTRL_AP.
	eraseMode := "ERASE_ALL"
	if opts.PreserveState {
		eraseMode = "ERASE_RANGES_TOUCHED_BY_FIRMWARE"
		fmt.Println("  Using ERASE_RANGES_TOUCHED_BY_FIRMWARE (preserving UICR)")
	} else {
		fmt.Println("  Using ERASE_ALL (per-core erase)")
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
			"--family", "nrf53",
			"--options", fmt.Sprintf("chip_erase_mode=%s,verify=VERIFY_READ", eraseMode),
		}

		out, err := RunNrfutil(args...)
		if err != nil {
			if strings.Contains(out, "Timed out") || strings.Contains(out, "Cannot connect") {
				fmt.Printf("  %s: nrfutil probe timeout — recovering and retrying...\n", t.label)
				KillJLink()
				n.Recover(t.recoverAP)
				KillJLink()
				time.Sleep(2 * time.Second)
				out, err = RunNrfutil(args...)
				if err != nil {
					if fErr := n.flashViaNrfjprog(t.hex, t.core, t.recoverAP, eraseMode); fErr == nil {
						fmt.Printf("  %s: OK (nrfjprog fallback)\n", t.label)
						KillJLink()
						continue
					}
					return fmt.Errorf("flash %s: nrfutil timed out and nrfjprog fallback failed\n"+
						"  Try: unplug and replug the J-Link USB cable", t.label)
				}
				fmt.Printf("  %s: Verified OK (after probe recover)\n", t.label)
				KillJLink()
				continue
			}
			if strings.Contains(out, "ap-protection") || strings.Contains(out, "NotAvailableBecauseProtection") || strings.Contains(out, "memory protection") {
				fmt.Printf("  %s: APPROTECT blocks flash — recovering %s and retrying...\n", t.label, t.recoverAP)
				KillJLink()
				if recErr := n.Recover(t.recoverAP); recErr != nil {
					return fmt.Errorf("flash %s (APPROTECT recover %s): %w", t.label, t.recoverAP, recErr)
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
	RunNrfutil("device", "reset", "--serial-number", n.serial, "--family", "nrf53")
	KillJLink()

	station.ToggleBluetooth()

	fmt.Println("\n=== Flash complete ===")
	return nil
}

func (n *NrfutilProgrammer) Recover(coproc string) error {
	core := nrfutilCore(coproc)

	// Try standard recover first. Even if it fails, the CTRL-AP ERASEALL
	// part often succeeds, leaving the debug port temporarily open.
	out, err := RunNrfutil("device", "recover", "--serial-number", n.serial, "--core", core, "--family", "nrf53")
	if err == nil {
		KillJLink()
		return nil
	}
	recoverErr := fmt.Errorf("recover %s: %w\nOutput: %s", core, err, out)

	// Don't kill J-Link — the CTRL-AP override may still be active.
	// Immediately erase + write APPROTECT disable values.
	fmt.Printf("  Recover failed — erasing+unlocking %s...\n", core)
	if err := n.eraseAndUnlockOpen(core); err == nil {
		fmt.Printf("  Erase+unlock %s: OK\n", core)
		KillJLink()
		return nil
	}

	// DLL may be corrupted. Kill J-Link, wait, retry with fresh session.
	KillJLink()
	time.Sleep(2 * time.Second)
	fmt.Printf("  Retrying recover %s with fresh J-Link session...\n", core)
	out, err = RunNrfutil("device", "recover", "--serial-number", n.serial, "--core", core, "--family", "nrf53")
	if err == nil {
		KillJLink()
		return nil
	}
	// One more try: erase after fresh recover opened CTRL-AP
	if err := n.eraseAndUnlockOpen(core); err == nil {
		fmt.Printf("  Erase+unlock %s: OK (retry)\n", core)
		KillJLink()
		return nil
	}

	// Last resort: batch approach
	KillJLink()
	time.Sleep(2 * time.Second)
	if err := n.batchEraseAndUnlock(core); err == nil {
		fmt.Printf("  Batch erase+unlock %s: OK (fallback)\n", core)
		KillJLink()
		return nil
	}
	return fmt.Errorf("recover+erase %s all failed: %w", core, recoverErr)
}

// eraseAndUnlockOpen erases the chip and writes APPROTECT disable values.
// Must be called while the debug port is still open (e.g. right after a failed
// recover, before KillJLink). Each nrfutil invocation reuses the J-Link DLL's
// cached CTRL-AP override.
func (n *NrfutilProgrammer) eraseAndUnlockOpen(core string) error {
	out, err := RunNrfutil("device", "erase", "--all",
		"--serial-number", n.serial, "--core", core, "--family", "nrf53")
	if err != nil {
		return fmt.Errorf("erase: %w\nOutput: %s", err, out)
	}
	// Write CTRLAP registers to keep debug port open (best-effort — secure register may fail)
	for _, addr := range []string{"0x50004000", "0x50004004"} {
		RunNrfutil("device", "write", "--address", addr, "--value", "0x50FA50FA",
			"--direct", "--serial-number", n.serial, "--family", "nrf53")
	}
	// Write UICR APPROTECT + SECUREAPPROTECT so protection stays disabled after reset.
	// nRF5340 UICR_S: APPROTECT at offset 0x000, SECUREAPPROTECT at offset 0x01C.
	for _, addr := range []string{"0x00FF8000", "0x00FF801C"} {
		out, werr := RunNrfutil("device", "write", "--address", addr, "--value", "0x50FA50FA",
			"--serial-number", n.serial, "--family", "nrf53")
		if werr != nil {
			fmt.Printf("  UICR write %s: %s\n", addr, strings.TrimSpace(out))
		}
	}
	return nil
}

// batchEraseAndUnlock erases the chip and disables APPROTECT+SECUREAPPROTECT
// in a single J-Link session via nrfutil batch-execute. Keeping one session
// ensures the CTRL-AP override persists for the UICR writes.
func (n *NrfutilProgrammer) batchEraseAndUnlock(core string) error {
	batchFile, err := os.CreateTemp("", "nrf-batch-*.json")
	if err != nil {
		return fmt.Errorf("create batch file: %w", err)
	}
	batchPath := batchFile.Name()
	batchFile.Close()
	defer os.Remove(batchPath)

	// Build batch: erase + write APPROTECT disable values to UICR
	type batchStep struct {
		args []string
	}
	steps := []batchStep{
		{[]string{"device", "erase", "--all", "--core", core, "--append-batch", batchPath}},
		{[]string{"device", "write", "--address", "0x50004000", "--value", "0x50FA50FA", "--direct", "--append-batch", batchPath}},
		{[]string{"device", "write", "--address", "0x50004004", "--value", "0x50FA50FA", "--direct", "--append-batch", batchPath}},
		{[]string{"device", "write", "--address", "0x00FF8000", "--value", "0x50FA50FA", "--append-batch", batchPath}},
		{[]string{"device", "write", "--address", "0x00FF801C", "--value", "0x50FA50FA", "--append-batch", batchPath}},
	}
	for _, s := range steps {
		if _, err := RunNrfutil(s.args...); err != nil {
			return fmt.Errorf("batch append: %w", err)
		}
	}

	out, err := RunNrfutil("device", "batch-execute",
		"--batch-file", batchPath,
		"--serial-number", n.serial,
		"--family", "nrf53",
		"--swd-clock-frequency", "4000")
	if err != nil {
		return fmt.Errorf("batch erase+unlock: %w\nOutput: %s", err, out)
	}
	return nil
}

func (n *NrfutilProgrammer) Reset() error {
	_, err := RunNrfutil("device", "reset", "--serial-number", n.serial, "--family", "nrf53")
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
		"--family", "nrf53",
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
		"--family", "nrf53",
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
		"--serial-number", n.serial,
		"--family", "nrf53"}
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

func (n *NrfutilProgrammer) flashViaNrfjprog(hexPath, core, recoverAP, eraseMode string) error {
	if _, err := exec.LookPath("nrfjprog"); err != nil {
		return fmt.Errorf("nrfjprog not installed")
	}
	KillJLink()
	time.Sleep(1 * time.Second)

	coproc := "CP_APPLICATION"
	if core == "Network" {
		coproc = "CP_NETWORK"
	}

	fmt.Printf("  nrfutil broken — falling back to nrfjprog for %s...\n", core)

	out, err := RunNrfjprog("--recover", "--coprocessor", coproc, "-f", "NRF53", "--snr", n.serial)
	if err != nil {
		fmt.Printf("  nrfjprog recover: %s\n", strings.TrimSpace(out))
	}
	KillJLink()
	time.Sleep(1 * time.Second)

	eraseFlag := "--chiperase"
	if eraseMode == "ERASE_RANGES_TOUCHED_BY_FIRMWARE" {
		eraseFlag = "--sectorerase"
	}

	out, err = RunNrfjprog("--program", hexPath, eraseFlag, "--verify",
		"--coprocessor", coproc, "-f", "NRF53", "--snr", n.serial)
	KillJLink()
	if err != nil {
		return fmt.Errorf("nrfjprog flash %s: %w\nOutput: %s", core, err, out)
	}
	return nil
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
