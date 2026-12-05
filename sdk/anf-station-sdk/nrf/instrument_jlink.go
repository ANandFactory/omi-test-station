package nrf

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	station "anf-station-sdk/station"
)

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
		resolved, err := AutoDetectUART()
		if err != nil {
			fmt.Printf("  UART auto-detect: %v\n", err)
		} else {
			u.port = resolved
		}
	}
	u.open = true
	return nil
}

func (u *JLinkUART) EnsurePort() error {
	if u.port != "" {
		return nil
	}
	return fmt.Errorf("no UART port configured — use --uart <port> (e.g. --uart COM4)")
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

// WaitAfterFlash pauses for hardware to stabilize after flash.
func WaitAfterFlash() {
	time.Sleep(1 * time.Second)
}
