package nrf

import (
	station "anf-station-sdk/station"
	"fmt"
	"github.com/spf13/pflag"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

func CmdFlash(args []string) error {
	fs := pflag.NewFlagSet("flash", pflag.ExitOnError)
	jlink := fs.String("jlink", "", "J-Link serial number")
	noRecover := fs.Bool("no-recover", false, "Skip recover step")
	preserveUICR := fs.Bool("preserve-uicr", false, "Use --sectorerase instead of --chiperase (preserves UICR serial from provisioning)")
	fs.Parse(args)

	serial := *jlink
	if serial == "" {
		detected, err := DetectJLink()
		if err != nil {
			return fmt.Errorf("no J-Link specified and auto-detect failed: %w", err)
		}
		serial = detected
		fmt.Printf("Auto-detected J-Link: %s\n", serial)
	}

	if err := CheckNrfjprog(); err != nil {
		return err
	}

	tmpDir, err := extractFirmware()
	if err != nil {
		return fmt.Errorf("extract firmware: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	appHexPath := filepath.Join(tmpDir, "merged.hex")
	netHexPath := filepath.Join(tmpDir, "merged_CPUNET.hex")

	return FlashDevice(serial, appHexPath, netHexPath, station.FlashOpts{
		FullErase:     !*noRecover,
		PreserveState: *preserveUICR,
	})
}

func CheckNrfjprog() error {
	_, err := exec.LookPath("nrfjprog")
	if err != nil {
		return fmt.Errorf("nrfjprog not found in PATH\n\n" +
			"Install Nordic nRF Command Line Tools:\n" +
			"  https://www.nordicsemi.com/Products/Development-tools/nRF-Command-Line-Tools\n\n" +
			"After installing, ensure 'nrfjprog' is in your PATH")
	}
	return nil
}

func DetectJLink() (string, error) {
	probes, err := ListJLinksWithPorts()
	if err != nil {
		return "", err
	}
	if len(probes) == 0 {
		return "", fmt.Errorf("no J-Link probes found")
	}
	if len(probes) == 1 {
		return probes[0].Serial, nil
	}
	var lines []string
	for _, p := range probes {
		lines = append(lines, fmt.Sprintf("  %s → %s", p.Serial, p.UARTPort))
	}
	return "", fmt.Errorf("multiple J-Link probes found:\n%s\nSpecify one with --jlink <serial>",
		strings.Join(lines, "\n"))
}

func extractFirmware() (string, error) {
	tmpDir, err := os.MkdirTemp("", "omi-fct-fw-*")
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "merged.hex"), station.AppHex(), 0644); err != nil {
		os.RemoveAll(tmpDir)
		return "", err
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "merged_CPUNET.hex"), station.NetHex(), 0644); err != nil {
		os.RemoveAll(tmpDir)
		return "", err
	}
	return tmpDir, nil
}

func KillJLink() {
	if runtime.GOOS == "windows" {
		exec.Command("taskkill", "/F", "/IM", "nrfjprog.exe").Run()
		exec.Command("taskkill", "/F", "/IM", "JLinkGUIServerCL.exe").Run()
	} else {
		for _, proc := range []string{"nrfjprog", "jlinkarm", "JLink", "JLinkGUIServer"} {
			exec.Command("pkill", "-9", "-f", proc).Run()
		}
	}
	time.Sleep(100 * time.Millisecond)
}

func FlashDevice(serial, appHexPath, netHexPath string, opts station.FlashOpts) error {
	prog := station.ActiveProgram()
	fmt.Printf("=== Flash nRF5340 (%s firmware) ===\n", prog.Name)
	fmt.Printf("  J-Link:  %s\n", serial)
	fmt.Printf("  APP hex: %s\n", appHexPath)
	fmt.Printf("  NET hex: %s\n", netHexPath)
	fmt.Println()

	KillJLink()

	hasNetHex := false
	if info, err := os.Stat(netHexPath); err == nil && info.Size() > 0 {
		hasNetHex = true
	}

	doRecover := opts.FullErase || opts.RecoverDebug
	preserve := opts.PreserveState
	if !preserve && !doRecover {
		if provisioned := hasUICRCache(serial); provisioned {
			fmt.Println("  Device has provisioned serial in UICR — auto-switching to --sectorerase")
			preserve = true
		}
	}

	if doRecover {
		recoverCores := []string{"CP_APPLICATION"}
		if hasNetHex {
			recoverCores = append(recoverCores, "CP_NETWORK")
		}
		for _, coproc := range recoverCores {
			fmt.Printf("Recovering %s...\n", coproc)
			out, err := RunNrfjprog("--recover", "-f", "NRF53", "--coprocessor", coproc, "--snr", serial)
			if err != nil {
				return fmt.Errorf("recover %s: %w\nOutput: %s", coproc, err, out)
			}
			fmt.Printf("  %s: OK\n", coproc)
			KillJLink()
		}
		time.Sleep(2 * time.Second)
		fmt.Println("Disabling SECUREAPPROTECT...")
		if err := DisableSecureAPProtect(serial); err != nil {
			return fmt.Errorf("disable SECUREAPPROTECT after recover: %w", err)
		}
		fmt.Println("  SECUREAPPROTECT: disabled")
	}

	type flashTarget struct {
		label, hex, coproc string
	}
	targets := []flashTarget{
		{"APP", appHexPath, "CP_APPLICATION"},
	}
	if hasNetHex {
		targets = append(targets, flashTarget{"NET", netHexPath, "CP_NETWORK"})
	} else {
		fmt.Println("  NET hex: empty — skipping network core flash")
	}

	eraseFlag := "--chiperase"
	if preserve {
		eraseFlag = "--sectorerase"
		fmt.Println("  Using --sectorerase (preserving UICR cache)")
	}

	for _, t := range targets {
		fmt.Printf("Flashing %s core...\n", t.label)
		var flashErr error
		maxAttempts := 1
		if preserve {
			maxAttempts = 3
		}
		for attempt := 1; attempt <= maxAttempts; attempt++ {
			if attempt > 1 {
				fmt.Printf("  Retrying --sectorerase (attempt %d/%d)...\n", attempt, maxAttempts)
				KillJLink()
				time.Sleep(2 * time.Second)
			}
			out, err := RunNrfjprog("--program", t.hex, "-f", "NRF53",
				"--coprocessor", t.coproc, eraseFlag, "--verify", "--snr", serial)
			if err != nil {
				if strings.Contains(out, "Verify successful") {
					fmt.Printf("  %s: Verified OK (timeout in cleanup — expected with J-Link V9)\n", t.label)
					flashErr = nil
					break
				}
				// APPROTECT blocking sectorerase — recover and retry with chiperase
				if preserve && strings.Contains(out, "ap-protection is enabled") {
					fmt.Printf("  %s: APPROTECT blocks --sectorerase. Recovering device...\n", t.label)
					recoverOut, recoverErr := RunNrfjprog("--recover", "-f", "NRF53", "--coprocessor", t.coproc, "--snr", serial)
					KillJLink()
					if recoverErr != nil {
						return fmt.Errorf("recover for APPROTECT: %w\nOutput: %s", recoverErr, recoverOut)
					}
					time.Sleep(2 * time.Second)
					if err := DisableSecureAPProtect(serial); err != nil {
						return fmt.Errorf("disable SECUREAPPROTECT after APPROTECT recover: %w", err)
					}
					fmt.Println("  UICR cache cleared by recovery (identity preserved in platform DB)")
					out2, err2 := RunNrfjprog("--program", t.hex, "-f", "NRF53",
						"--coprocessor", t.coproc, "--chiperase", "--verify", "--snr", serial)
					if err2 != nil && !strings.Contains(out2, "Verify successful") {
						return fmt.Errorf("flash %s after recover: %w\nOutput: %s", t.label, err2, out2)
					}
					fmt.Printf("  %s: Verified OK (after recover + chiperase)\n", t.label)
					flashErr = nil
					break
				}
				flashErr = fmt.Errorf("flash %s: %w\nOutput: %s", t.label, err, out)
				if !preserve {
					return flashErr
				}
				fmt.Printf("  %s: attempt %d failed — %v\n", t.label, attempt, err)
				continue
			}
			if strings.Contains(out, "Verify successful") {
				fmt.Printf("  %s: Verified OK\n", t.label)
				flashErr = nil
				break
			}
			flashErr = fmt.Errorf("flash %s: verify not confirmed\nOutput: %s", t.label, out)
			if !preserve {
				return flashErr
			}
		}
		if flashErr != nil {
			return fmt.Errorf("%w\n\n  Flash failed after %d attempts.\n"+
				"  Re-seat the J-Link probe and try again.", flashErr, maxAttempts)
		}
		KillJLink()
	}

	fmt.Println("Resetting device...")
	RunNrfjprog("--reset", "-f", "NRF53", "--snr", serial)
	KillJLink()

	toggleBluetooth()

	fmt.Println("\n=== Flash complete ===")
	return nil
}

func hasUICRCache(jlinkSerial string) bool {
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			time.Sleep(500 * time.Millisecond)
		}
		out, err := RunNrfjprog("--memrd", "0x00FF8200", "--n", "4", "-f", "NRF53", "--snr", jlinkSerial)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(out, "\n") {
			if strings.HasPrefix(line, "0x00FF8200:") {
				parts := strings.Fields(strings.SplitN(line, ":", 2)[1])
				if len(parts) > 0 && strings.TrimSpace(strings.Split(parts[0], "|")[0]) == "4F4D4931" {
					return true
				}
				return false
			}
		}
	}
	return false
}

func RunNrfjprog(args ...string) (string, error) {
	ctx := exec.Command("nrfjprog", args...)
	out, err := ctx.CombinedOutput()
	return string(out), err
}

func ReadChipUID(jlinkSerial string) string {
	out, err := RunNrfjprog("--memrd", "0x00FF0204", "--n", "8", "-f", "NRF53", "--snr", jlinkSerial)
	KillJLink()
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "0x00FF0204:") {
			parts := strings.Fields(strings.Split(strings.Split(line, ":")[1], "|")[0])
			if len(parts) >= 2 {
				w0, e0 := parseHex32(parts[0])
				w1, e1 := parseHex32(parts[1])
				if e0 == nil && e1 == nil {
					b := make([]byte, 8)
					b[0] = byte(w0)
					b[1] = byte(w0 >> 8)
					b[2] = byte(w0 >> 16)
					b[3] = byte(w0 >> 24)
					b[4] = byte(w1)
					b[5] = byte(w1 >> 8)
					b[6] = byte(w1 >> 16)
					b[7] = byte(w1 >> 24)
					return fmt.Sprintf("%x", b)
				}
			}
		}
	}
	return ""
}

func ReadFICRInfo(jlinkSerial string) station.HardwareIDs {
	result := station.HardwareIDs{}
	out, err := RunNrfjprog("--memrd", "0x00FF0200", "--n", "32", "-f", "NRF53", "--snr", jlinkSerial)
	KillJLink()
	if err == nil {
		var raw []byte
		for _, line := range strings.Split(out, "\n") {
			if strings.HasPrefix(line, "0x00FF02") {
				parts := strings.Fields(strings.Split(strings.Split(line, ":")[1], "|")[0])
				for _, p := range parts {
					w, e := parseHex32(p)
					if e != nil {
						continue
					}
					raw = append(raw, byte(w), byte(w>>8), byte(w>>16), byte(w>>24))
				}
			}
		}
		if len(raw) >= 32 {
			part := uint32(raw[12]) | uint32(raw[13])<<8 | uint32(raw[14])<<16 | uint32(raw[15])<<24
			variantRaw := uint32(raw[16]) | uint32(raw[17])<<8 | uint32(raw[18])<<16 | uint32(raw[19])<<24
			pkg := uint32(raw[20]) | uint32(raw[21])<<8 | uint32(raw[22])<<16 | uint32(raw[23])<<24
			ramKB := uint32(raw[24]) | uint32(raw[25])<<8 | uint32(raw[26])<<16 | uint32(raw[27])<<24
			flashKB := uint32(raw[28]) | uint32(raw[29])<<8 | uint32(raw[30])<<16 | uint32(raw[31])<<24

			result.ChipFamily = fmt.Sprintf("0x%04X", part)
			vBytes := []byte{byte(variantRaw >> 24), byte(variantRaw >> 16), byte(variantRaw >> 8), byte(variantRaw)}
			result.ChipVariant = strings.TrimRight(string(vBytes), "\x00")
			result.ChipPackage = fmt.Sprintf("0x%04X", pkg)
			result.RAMKB = int(ramKB)
			result.FlashKB = int(flashKB)
		}
	}

	out, err = RunNrfjprog("--memrd", "0x00FF00A4", "--n", "8", "-f", "NRF53", "--snr", jlinkSerial)
	KillJLink()
	if err == nil {
		for _, line := range strings.Split(out, "\n") {
			if strings.HasPrefix(line, "0x00FF00A4:") {
				parts := strings.Fields(strings.Split(strings.Split(line, ":")[1], "|")[0])
				if len(parts) >= 2 {
					a0, e0 := parseHex32(parts[0])
					a1, e1 := parseHex32(parts[1])
					if e0 == nil && e1 == nil && !(a0 == 0xFFFFFFFF && a1 == 0xFFFFFFFF) {
						bt48 := (uint64(a1&0xFFFF) << 32) | uint64(a0)
						result.BTAddr = fmt.Sprintf("%02X:%02X:%02X:%02X:%02X:%02X",
							byte(bt48>>40), byte(bt48>>32), byte(bt48>>24),
							byte(bt48>>16), byte(bt48>>8), byte(bt48))
					}
				}
			}
		}
	}
	return result
}

func readUICRBlock(jlinkSerial string) []byte {
	out, err := RunNrfjprog("--memrd", "0x00FF8200", "--n", "48", "-f", "NRF53", "--snr", jlinkSerial)
	KillJLink()
	if err != nil {
		return nil
	}
	var raw []byte
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "0x00FF82") {
			parts := strings.Fields(strings.Split(strings.Split(line, ":")[1], "|")[0])
			for _, p := range parts {
				w, e := parseHex32(p)
				if e != nil {
					continue
				}
				raw = append(raw, byte(w), byte(w>>8), byte(w>>16), byte(w>>24))
			}
		}
	}
	return raw
}

func ReadUICRSerial(jlinkSerial string) string {
	raw := readUICRBlock(jlinkSerial)
	if len(raw) < 32 {
		return ""
	}
	magic := uint32(raw[0]) | uint32(raw[1])<<8 | uint32(raw[2])<<16 | uint32(raw[3])<<24
	if magic != 0x4F4D4931 {
		return ""
	}
	length := uint32(raw[4]) | uint32(raw[5])<<8 | uint32(raw[6])<<16 | uint32(raw[7])<<24
	if length == 0 || length > 24 {
		return ""
	}
	return string(raw[8 : 8+length])
}

func ReadUICRBoardRev(jlinkSerial string) string {
	raw := readUICRBlock(jlinkSerial)
	if len(raw) < 48 {
		return ""
	}
	magic := uint32(raw[0]) | uint32(raw[1])<<8 | uint32(raw[2])<<16 | uint32(raw[3])<<24
	if magic != 0x4F4D4931 {
		return ""
	}
	revLen := uint32(raw[32]) | uint32(raw[33])<<8 | uint32(raw[34])<<16 | uint32(raw[35])<<24
	if revLen == 0 || revLen > 12 || revLen == 0xFFFFFFFF {
		return ""
	}
	return string(raw[36 : 36+revLen])
}

func WriteUICRBoardRev(jlinkSerial, boardRev string) error {
	if len(boardRev) > 12 {
		return fmt.Errorf("board rev too long: %d bytes (max 12)", len(boardRev))
	}

	if err := uicrMemwr(jlinkSerial, "0x00FF8220", fmt.Sprintf("0x%08X", len(boardRev)), "write rev_len"); err != nil {
		return err
	}

	data := []byte(boardRev)
	for len(data)%4 != 0 {
		data = append(data, 0)
	}
	for i := 0; i < len(data); i += 4 {
		val := uint32(data[i]) | uint32(data[i+1])<<8 | uint32(data[i+2])<<16 | uint32(data[i+3])<<24
		addr := 0x00FF8224 + i
		if err := uicrMemwr(jlinkSerial, fmt.Sprintf("0x%08X", addr), fmt.Sprintf("0x%08X", val), fmt.Sprintf("write rev @0x%08X", addr)); err != nil {
			return err
		}
	}

	readback := ReadUICRBoardRev(jlinkSerial)
	if readback != boardRev {
		return fmt.Errorf("verify failed: wrote %q, read back %q", boardRev, readback)
	}
	return nil
}

// DisableSecureAPProtect writes 0x50FA50FA to SECUREAPPROTECT registers
// (0x50004000 PROTECT and 0x50004004 SECUREPROTECT) on nRF5340.
// Must be called after every --recover because golden firmware re-enables
// APPROTECT on boot, leaving the device locked for subsequent debug access.
func DisableSecureAPProtect(jlinkSerial string) error {
	for _, addr := range []string{"0x50004000", "0x50004004"} {
		out, err := RunNrfjprog("--memwr", addr, "--val", "0x50FA50FA", "-f", "NRF53", "--snr", jlinkSerial)
		KillJLink()
		if err != nil {
			return fmt.Errorf("SECUREAPPROTECT disable at %s: %w\nOutput: %s", addr, err, out)
		}
	}
	return nil
}

func uicrMemwr(jlinkSerial, addr, val, label string) error {
	for attempt := 0; attempt < 3; attempt++ {
		out, err := RunNrfjprog("--memwr", addr, "--val", val, "-f", "NRF53", "--snr", jlinkSerial)
		KillJLink()
		if err == nil {
			return nil
		}
		if attempt < 2 {
			fmt.Printf("  UICR %s retry %d: %s\n", label, attempt+1, strings.TrimSpace(out))
			time.Sleep(2 * time.Second)
			continue
		}
		return fmt.Errorf("%s: %w\nOutput: %s", label, err, out)
	}
	return nil
}

func WriteUICRSerial(jlinkSerial, serialStr string) error {
	// Write magic "OMI1" = 0x4F4D4931
	if err := uicrMemwr(jlinkSerial, "0x00FF8200", "0x4F4D4931", "write magic"); err != nil {
		return err
	}

	// Write serial length
	if err := uicrMemwr(jlinkSerial, "0x00FF8204", fmt.Sprintf("0x%08X", len(serialStr)), "write length"); err != nil {
		return err
	}

	// Write serial string in 4-byte words
	data := []byte(serialStr)
	for len(data)%4 != 0 {
		data = append(data, 0)
	}
	for i := 0; i < len(data); i += 4 {
		val := uint32(data[i]) | uint32(data[i+1])<<8 | uint32(data[i+2])<<16 | uint32(data[i+3])<<24
		addr := 0x00FF8208 + i
		if err := uicrMemwr(jlinkSerial, fmt.Sprintf("0x%08X", addr), fmt.Sprintf("0x%08X", val), fmt.Sprintf("write word @0x%08X", addr)); err != nil {
			return err
		}
	}

	readback := ReadUICRSerial(jlinkSerial)
	if readback != serialStr {
		return fmt.Errorf("verify failed: wrote %q, read back %q", serialStr, readback)
	}
	return nil
}

// Programmer-based UICR/FICR functions — route through instrument (nrfutil native).
// These replace the jlinkSerial-based helpers when an instrument is available.

func ReadChipUIDViaInstrument(prog station.Programmer) string {
	raw, err := prog.ReadMemory(0x00FF0204, 8)
	if err != nil || len(raw) < 8 {
		return ""
	}
	return fmt.Sprintf("%x", raw)
}

func ReadFICRInfoViaInstrument(prog station.Programmer) station.HardwareIDs {
	result := station.HardwareIDs{}
	raw, err := prog.ReadMemory(0x00FF0200, 32)
	if err == nil && len(raw) >= 32 {
		part := uint32(raw[12]) | uint32(raw[13])<<8 | uint32(raw[14])<<16 | uint32(raw[15])<<24
		variantRaw := uint32(raw[16]) | uint32(raw[17])<<8 | uint32(raw[18])<<16 | uint32(raw[19])<<24
		pkg := uint32(raw[20]) | uint32(raw[21])<<8 | uint32(raw[22])<<16 | uint32(raw[23])<<24
		ramKB := uint32(raw[24]) | uint32(raw[25])<<8 | uint32(raw[26])<<16 | uint32(raw[27])<<24
		flashKB := uint32(raw[28]) | uint32(raw[29])<<8 | uint32(raw[30])<<16 | uint32(raw[31])<<24
		result.ChipFamily = fmt.Sprintf("0x%04X", part)
		vBytes := []byte{byte(variantRaw >> 24), byte(variantRaw >> 16), byte(variantRaw >> 8), byte(variantRaw)}
		result.ChipVariant = strings.TrimRight(string(vBytes), "\x00")
		result.ChipPackage = fmt.Sprintf("0x%04X", pkg)
		result.RAMKB = int(ramKB)
		result.FlashKB = int(flashKB)
	}
	btRaw, err := prog.ReadMemory(0x00FF00A4, 8)
	if err == nil && len(btRaw) >= 8 {
		a0 := uint32(btRaw[0]) | uint32(btRaw[1])<<8 | uint32(btRaw[2])<<16 | uint32(btRaw[3])<<24
		a1 := uint32(btRaw[4]) | uint32(btRaw[5])<<8 | uint32(btRaw[6])<<16 | uint32(btRaw[7])<<24
		if !(a0 == 0xFFFFFFFF && a1 == 0xFFFFFFFF) {
			bt48 := (uint64(a1&0xFFFF) << 32) | uint64(a0)
			result.BTAddr = fmt.Sprintf("%02X:%02X:%02X:%02X:%02X:%02X",
				byte(bt48>>40), byte(bt48>>32), byte(bt48>>24),
				byte(bt48>>16), byte(bt48>>8), byte(bt48))
		}
	}
	result.ChipUID = ReadChipUIDViaInstrument(prog)
	return result
}

func readUICRBlockViaInstrument(prog station.Programmer) []byte {
	raw, err := prog.ReadMemory(0x00FF8200, 48)
	if err != nil {
		return nil
	}
	return raw
}

func ReadUICRSerialViaInstrument(prog station.Programmer) string {
	raw := readUICRBlockViaInstrument(prog)
	if len(raw) < 32 {
		return ""
	}
	magic := uint32(raw[0]) | uint32(raw[1])<<8 | uint32(raw[2])<<16 | uint32(raw[3])<<24
	if magic != 0x4F4D4931 {
		return ""
	}
	length := uint32(raw[4]) | uint32(raw[5])<<8 | uint32(raw[6])<<16 | uint32(raw[7])<<24
	if length == 0 || length > 24 {
		return ""
	}
	return string(raw[8 : 8+length])
}

func ReadUICRBoardRevViaInstrument(prog station.Programmer) string {
	raw := readUICRBlockViaInstrument(prog)
	if len(raw) < 48 {
		return ""
	}
	magic := uint32(raw[0]) | uint32(raw[1])<<8 | uint32(raw[2])<<16 | uint32(raw[3])<<24
	if magic != 0x4F4D4931 {
		return ""
	}
	revLen := uint32(raw[32]) | uint32(raw[33])<<8 | uint32(raw[34])<<16 | uint32(raw[35])<<24
	if revLen == 0 || revLen > 12 || revLen == 0xFFFFFFFF {
		return ""
	}
	return string(raw[36 : 36+revLen])
}

type UICRIdentity struct {
	Serial   string
	BoardRev string
}

func ReadUICRIdentityViaInstrument(prog station.Programmer) UICRIdentity {
	raw := readUICRBlockViaInstrument(prog)
	var id UICRIdentity
	if len(raw) < 32 {
		return id
	}
	magic := uint32(raw[0]) | uint32(raw[1])<<8 | uint32(raw[2])<<16 | uint32(raw[3])<<24
	if magic != 0x4F4D4931 {
		return id
	}
	length := uint32(raw[4]) | uint32(raw[5])<<8 | uint32(raw[6])<<16 | uint32(raw[7])<<24
	if length > 0 && length <= 24 {
		id.Serial = string(raw[8 : 8+length])
	}
	if len(raw) >= 48 {
		revLen := uint32(raw[32]) | uint32(raw[33])<<8 | uint32(raw[34])<<16 | uint32(raw[35])<<24
		if revLen > 0 && revLen <= 12 && revLen != 0xFFFFFFFF {
			id.BoardRev = string(raw[36 : 36+revLen])
		}
	}
	return id
}

func WriteUICRSerialViaInstrument(prog station.Programmer, serialStr string) error {
	if err := prog.WriteMemory(0x00FF8200, 0x4F4D4931); err != nil {
		return fmt.Errorf("write magic: %w", err)
	}
	if err := prog.WriteMemory(0x00FF8204, uint32(len(serialStr))); err != nil {
		return fmt.Errorf("write length: %w", err)
	}
	data := []byte(serialStr)
	for len(data)%4 != 0 {
		data = append(data, 0)
	}
	for i := 0; i < len(data); i += 4 {
		val := uint32(data[i]) | uint32(data[i+1])<<8 | uint32(data[i+2])<<16 | uint32(data[i+3])<<24
		addr := uint32(0x00FF8208 + i)
		if err := prog.WriteMemory(addr, val); err != nil {
			return fmt.Errorf("write serial @0x%08X: %w", addr, err)
		}
	}
	readback := ReadUICRSerialViaInstrument(prog)
	if readback != serialStr {
		return fmt.Errorf("verify failed: wrote %q, read back %q", serialStr, readback)
	}
	return nil
}

func WriteUICRBoardRevViaInstrument(prog station.Programmer, boardRev string) error {
	if len(boardRev) > 12 {
		return fmt.Errorf("board rev too long: %d bytes (max 12)", len(boardRev))
	}
	if err := prog.WriteMemory(0x00FF8220, uint32(len(boardRev))); err != nil {
		return fmt.Errorf("write rev_len: %w", err)
	}
	data := []byte(boardRev)
	for len(data)%4 != 0 {
		data = append(data, 0)
	}
	for i := 0; i < len(data); i += 4 {
		val := uint32(data[i]) | uint32(data[i+1])<<8 | uint32(data[i+2])<<16 | uint32(data[i+3])<<24
		addr := uint32(0x00FF8224 + i)
		if err := prog.WriteMemory(addr, val); err != nil {
			return fmt.Errorf("write rev @0x%08X: %w", addr, err)
		}
	}
	readback := ReadUICRBoardRevViaInstrument(prog)
	if readback != boardRev {
		return fmt.Errorf("verify failed: wrote %q, read back %q", boardRev, readback)
	}
	return nil
}

func HasUICRCacheViaInstrument(prog station.Programmer) bool {
	raw, err := prog.ReadMemory(0x00FF8200, 4)
	if err != nil || len(raw) < 4 {
		return false
	}
	magic := uint32(raw[0]) | uint32(raw[1])<<8 | uint32(raw[2])<<16 | uint32(raw[3])<<24
	return magic == 0x4F4D4931
}

func VerifyUICRGateViaInstrument(prog station.Programmer, expectedSerial string) station.TestResult {
	actual := ReadUICRSerialViaInstrument(prog)
	if actual == "" {
		return station.TestResult{
			TestID: "shipping_gate", Verdict: "FAIL",
			Measured: "empty", LowerLimit: expectedSerial, UpperLimit: expectedSerial,
			Comparator: "EQ", Units: "serial",
			Detail: "UICR serial empty after golden flash",
		}
	}
	if actual != expectedSerial {
		return station.TestResult{
			TestID: "shipping_gate", Verdict: "FAIL",
			Measured: actual, LowerLimit: expectedSerial, UpperLimit: expectedSerial,
			Comparator: "EQ", Units: "serial",
			Detail: fmt.Sprintf("UICR serial mismatch: got %q, expected %q", actual, expectedSerial),
		}
	}
	return station.TestResult{
		TestID: "shipping_gate", Verdict: "PASS",
		Measured: actual, LowerLimit: expectedSerial, UpperLimit: expectedSerial,
		Comparator: "EQ", Units: "serial",
		Detail: "Device ready to ship: UICR serial verified",
	}
}

func parseHex32(s string) (uint32, error) {
	s = strings.TrimPrefix(s, "0x")
	s = strings.TrimPrefix(s, "0X")
	v, err := fmt.Sscanf(s, "%x", new(uint32))
	if err != nil || v != 1 {
		return 0, fmt.Errorf("bad hex: %s", s)
	}
	var val uint32
	fmt.Sscanf(s, "%x", &val)
	return val, nil
}

func toggleBluetooth() {
	switch runtime.GOOS {
	case "darwin":
		if _, err := exec.LookPath("blueutil"); err == nil {
			fmt.Println("Toggling macOS Bluetooth...")
			exec.Command("blueutil", "--power", "0").Run()
			time.Sleep(1 * time.Second)
			exec.Command("blueutil", "--power", "1").Run()
			time.Sleep(1 * time.Second)
		}
	case "windows":
		fmt.Println("Toggling Windows Bluetooth...")
		exec.Command("powershell", "-c",
			"Get-PnpDevice -Class Bluetooth | Where-Object Status -eq OK | Disable-PnpDevice -Confirm:$false; "+
				"Start-Sleep -Seconds 1; "+
				"Get-PnpDevice -Class Bluetooth | Enable-PnpDevice -Confirm:$false").Run()
		time.Sleep(1 * time.Second)
	case "linux":
		if _, err := exec.LookPath("bluetoothctl"); err == nil {
			fmt.Println("Toggling Linux Bluetooth...")
			exec.Command("bluetoothctl", "power", "off").Run()
			time.Sleep(1 * time.Second)
			exec.Command("bluetoothctl", "power", "on").Run()
			time.Sleep(1 * time.Second)
		}
	}
	toggleAndroidBluetooth()
}

func toggleAndroidBluetooth() {
	// Intentionally empty: toggling Android BLE breaks the companion app's
	// BluetoothAdapter, causing subsequent scans to return 0 devices.
	// The Friend app (com.friend.ios.dev) is disabled via pm disable-user.
}
