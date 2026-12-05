package nrf

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	station "anf-station-sdk/station"
)

// JLinkProgrammer implements Programmer using nrfjprog + J-Link probe.
type JLinkProgrammer struct {
	serial string
	open   bool
}

func NewJLinkProgrammer(serial string) *JLinkProgrammer {
	return &JLinkProgrammer{serial: serial}
}

func (j *JLinkProgrammer) Name() string { return "jlink:" + j.serial }

func (j *JLinkProgrammer) Open(ctx context.Context) error {
	if j.open {
		return nil
	}
	if err := CheckNrfjprog(); err != nil {
		return err
	}
	if j.serial == "" {
		detected, err := DetectJLink()
		if err != nil {
			return fmt.Errorf("no J-Link specified and auto-detect failed: %w", err)
		}
		j.serial = detected
	}
	j.open = true
	return nil
}

func (j *JLinkProgrammer) Close() error {
	if !j.open {
		return nil
	}
	KillJLink()
	j.open = false
	return nil
}

func (j *JLinkProgrammer) IsOpen() bool { return j.open }

func (j *JLinkProgrammer) ProbeSerial() string { return j.serial }

func (j *JLinkProgrammer) Flash(images []string, opts station.FlashOpts) error {
	appHex := ""
	netHex := ""
	if len(images) > 0 {
		appHex = images[0]
	}
	if len(images) > 1 {
		netHex = images[1]
	}
	return FlashDevice(j.serial, appHex, netHex, opts)
}

func (j *JLinkProgrammer) Recover(coproc string) error {
	out, err := RunNrfjprog("--recover", "-f", "NRF53", "--coprocessor", coproc, "--snr", j.serial)
	if err != nil {
		return fmt.Errorf("recover %s: %w\nOutput: %s", coproc, err, out)
	}
	KillJLink()
	return nil
}

func (j *JLinkProgrammer) Reset() error {
	_, err := RunNrfjprog("--reset", "-f", "NRF53", "--snr", j.serial)
	KillJLink()
	return err
}

func (j *JLinkProgrammer) Verify(hexPath, coproc string) error {
	out, err := RunNrfjprog("--verify", hexPath, "-f", "NRF53", "--coprocessor", coproc, "--snr", j.serial)
	if err != nil {
		return fmt.Errorf("verify: %w\nOutput: %s", err, out)
	}
	KillJLink()
	return nil
}

func (j *JLinkProgrammer) ReadMemory(addr uint32, size int) ([]byte, error) {
	out, err := RunNrfjprog("--memrd", fmt.Sprintf("0x%08X", addr), "--n", fmt.Sprintf("%d", size), "-f", "NRF53", "--snr", j.serial)
	KillJLink()
	if err != nil {
		return nil, fmt.Errorf("memrd 0x%08X: %w", addr, err)
	}
	return parseMemrdOutput(out), nil
}

func (j *JLinkProgrammer) WriteMemory(addr uint32, val uint32) error {
	out, err := RunNrfjprog("--memwr", fmt.Sprintf("0x%08X", addr), "--val", fmt.Sprintf("0x%08X", val), "-f", "NRF53", "--snr", j.serial)
	KillJLink()
	if err != nil {
		return fmt.Errorf("memwr 0x%08X: %w\nOutput: %s", addr, err, out)
	}
	return nil
}

func parseMemrdOutput(out string) []byte {
	var raw []byte
	for _, line := range strings.Split(out, "\n") {
		if !strings.Contains(line, ":") {
			continue
		}
		parts := strings.Fields(strings.Split(strings.Split(line, ":")[1], "|")[0])
		for _, p := range parts {
			w, err := parseHex32(p)
			if err != nil {
				continue
			}
			raw = append(raw, byte(w), byte(w>>8), byte(w>>16), byte(w>>24))
		}
	}
	return raw
}

// JLinkDUTIdentifier implements DUTIdentifier using J-Link memory reads.
// Shares the J-Link probe with JLinkProgrammer.
type JLinkDUTIdentifier struct {
	serial string
	open   bool
}

func NewJLinkDUTIdentifier(serial string) *JLinkDUTIdentifier {
	return &JLinkDUTIdentifier{serial: serial}
}

func (d *JLinkDUTIdentifier) Name() string { return "jlink-id:" + d.serial }

func (d *JLinkDUTIdentifier) Open(ctx context.Context) error {
	if d.open {
		return nil
	}
	if d.serial == "" {
		detected, err := DetectJLink()
		if err != nil {
			return fmt.Errorf("no J-Link for DUT identification: %w", err)
		}
		d.serial = detected
	}
	d.open = true
	return nil
}

func (d *JLinkDUTIdentifier) Close() error {
	d.open = false
	return nil
}

func (d *JLinkDUTIdentifier) IsOpen() bool { return d.open }

func (d *JLinkDUTIdentifier) ReadSerial() string {
	return ReadUICRSerial(d.serial)
}

func (d *JLinkDUTIdentifier) ReadChipUID() string {
	return ReadChipUID(d.serial)
}

func (d *JLinkDUTIdentifier) ReadBoardRev() string {
	return ReadUICRBoardRev(d.serial)
}

func (d *JLinkDUTIdentifier) ReadHardwareIDs() station.HardwareIDs {
	return ReadFICRInfo(d.serial)
}

func (d *JLinkDUTIdentifier) HasCachedIdentity() bool {
	return hasUICRCache(d.serial)
}

// JLinkUART implements UARTTransport using J-Link VCOM.
// On macOS, delegates to pyUART subprocess. On Linux, uses direct serial.
type JLinkUART struct {
	jlinkSerial string
	port        string
	baud        int
	open        bool
}

func NewJLinkUART(jlinkSerial string, baud int) *JLinkUART {
	return &JLinkUART{jlinkSerial: jlinkSerial, baud: baud}
}

func (u *JLinkUART) Name() string {
	if u.port != "" {
		return "jlink-uart:" + u.port
	}
	return "jlink-uart:" + u.jlinkSerial
}

func (u *JLinkUART) Open(ctx context.Context) error {
	if u.open {
		return nil
	}
	if u.port == "" {
		resolved, err := ResolveJLinkUART(u.jlinkSerial)
		if err != nil {
			return fmt.Errorf("resolve UART for J-Link %s: %w", u.jlinkSerial, err)
		}
		u.port = resolved
	}
	u.open = true
	return nil
}

func (u *JLinkUART) Close() error {
	u.open = false
	return nil
}

func (u *JLinkUART) IsOpen() bool     { return u.open }
func (u *JLinkUART) Port() string     { return u.port }
func (u *JLinkUART) SetPort(p string) { u.port = p }
func (u *JLinkUART) SetTimeout(_ int) {}

func (u *JLinkUART) Send(cmd string) error {
	// Delegated to RunUARTTest — individual send not yet needed
	return fmt.Errorf("JLinkUART.Send: use RunUARTTest for command sequences")
}

func (u *JLinkUART) ReadLine() (string, error) {
	return "", fmt.Errorf("JLinkUART.ReadLine: use RunUARTTest for command sequences")
}

func (u *JLinkUART) Flush() error { return nil }

// FlashWithInstruments flashes firmware using the Programmer instrument.
// This is the instrument-aware equivalent of RunContext.Flash().
func FlashWithInstruments(prog station.Programmer, app, net []byte, opts station.FlashOpts) error {
	tmpDir, err := os.MkdirTemp("", "omi-fw-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpDir)

	appPath := filepath.Join(tmpDir, "merged.hex")
	netPath := filepath.Join(tmpDir, "merged_CPUNET.hex")

	if err := os.WriteFile(appPath, app, 0644); err != nil {
		return err
	}
	if err := os.WriteFile(netPath, net, 0644); err != nil {
		return err
	}

	return prog.Flash([]string{appPath, netPath}, opts)
}

// NewJLinkInstrumentSet creates an InstrumentSet for Config A/B (J-Link based station).
func NewJLinkInstrumentSet(jlinkSerial string, baud int) *station.InstrumentSet {
	return &station.InstrumentSet{
		Programmer:    NewJLinkProgrammer(jlinkSerial),
		DUTIdentifier: NewJLinkDUTIdentifier(jlinkSerial),
		UART:          NewJLinkUART(jlinkSerial, baud),
	}
}

// WaitAfterFlash pauses for hardware to stabilize after flash.
func WaitAfterFlash() {
	time.Sleep(1 * time.Second)
}
