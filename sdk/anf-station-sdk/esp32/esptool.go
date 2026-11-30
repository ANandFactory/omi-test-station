package esp32

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"anf-station-sdk/station"
)

type EsptoolProgrammer struct {
	Port     string
	Baud     int
	ChipType string
	opened   bool
}

func NewEsptoolProgrammer(port string) *EsptoolProgrammer {
	return &EsptoolProgrammer{
		Port:     port,
		Baud:     921600,
		ChipType: "esp32s3",
	}
}

func (e *EsptoolProgrammer) Name() string { return "esptool" }

func (e *EsptoolProgrammer) Open(ctx context.Context) error {
	if _, err := exec.LookPath("esptool.py"); err != nil {
		if _, err := exec.LookPath("esptool"); err != nil {
			return fmt.Errorf("esptool not found in PATH")
		}
	}
	e.opened = true
	return nil
}

func (e *EsptoolProgrammer) Close() error {
	e.opened = false
	return nil
}

func (e *EsptoolProgrammer) IsOpen() bool { return e.opened }

func (e *EsptoolProgrammer) esptoolCmd() string {
	if _, err := exec.LookPath("esptool.py"); err == nil {
		return "esptool.py"
	}
	return "esptool"
}

func (e *EsptoolProgrammer) Flash(images []string, opts station.FlashOpts) error {
	args := []string{
		"--chip", e.ChipType,
		"--port", e.Port,
		"--baud", fmt.Sprintf("%d", e.Baud),
	}

	if opts.FullErase {
		eraseCmd := exec.Command(e.esptoolCmd(), append(args, "erase_flash")...)
		if out, err := eraseCmd.CombinedOutput(); err != nil {
			return fmt.Errorf("erase_flash failed: %w\n%s", err, out)
		}
	}

	writeArgs := append(args, "write_flash", "--flash_mode", "dio", "--flash_size", "detect")
	for _, img := range images {
		writeArgs = append(writeArgs, "0x0", img)
	}

	cmd := exec.Command(e.esptoolCmd(), writeArgs...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("write_flash failed: %w\n%s", err, out)
	}
	return nil
}

func (e *EsptoolProgrammer) Recover(target string) error {
	return nil
}

func (e *EsptoolProgrammer) Reset() error {
	args := []string{
		"--chip", e.ChipType,
		"--port", e.Port,
		"--after", "hard_reset",
		"read_mac",
	}
	cmd := exec.Command(e.esptoolCmd(), args...)
	cmd.CombinedOutput()
	time.Sleep(2 * time.Second)
	return nil
}

func (e *EsptoolProgrammer) Verify(imagePath, target string) error {
	return fmt.Errorf("verify not implemented for esptool")
}

func (e *EsptoolProgrammer) ReadMemory(addr uint32, size int) ([]byte, error) {
	return nil, fmt.Errorf("ReadMemory not implemented for esptool")
}

func (e *EsptoolProgrammer) WriteMemory(addr uint32, val uint32) error {
	return fmt.Errorf("WriteMemory not implemented for esptool")
}

func (e *EsptoolProgrammer) ProbeSerial() string { return e.Port }

type EsptoolIdentifier struct {
	Port     string
	ChipType string
	mac      string
	serial   string
	opened   bool
}

func NewEsptoolIdentifier(port string) *EsptoolIdentifier {
	return &EsptoolIdentifier{
		Port:     port,
		ChipType: "esp32s3",
	}
}

func (e *EsptoolIdentifier) Name() string { return "esptool-identity" }

func (e *EsptoolIdentifier) Open(ctx context.Context) error {
	e.opened = true
	return e.readMAC()
}

func (e *EsptoolIdentifier) Close() error {
	e.opened = false
	return nil
}

func (e *EsptoolIdentifier) IsOpen() bool { return e.opened }

func (e *EsptoolIdentifier) readMAC() error {
	esptool := "esptool.py"
	if _, err := exec.LookPath(esptool); err != nil {
		esptool = "esptool"
	}

	args := []string{
		"--chip", e.ChipType,
		"--port", e.Port,
		"read_mac",
	}
	cmd := exec.Command(esptool, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("read_mac failed: %w", err)
	}

	for _, line := range strings.Split(string(out), "\n") {
		if strings.Contains(line, "MAC:") {
			parts := strings.SplitN(line, "MAC:", 2)
			if len(parts) == 2 {
				mac := strings.TrimSpace(parts[1])
				mac = strings.ReplaceAll(mac, ":", "")
				e.mac = strings.ToUpper(mac)
				e.serial = "GLASS-" + e.mac
				return nil
			}
		}
	}
	return fmt.Errorf("could not parse MAC from esptool output")
}

func (e *EsptoolIdentifier) ReadSerial() string       { return e.serial }
func (e *EsptoolIdentifier) ReadChipUID() string       { return e.mac }
func (e *EsptoolIdentifier) ReadBoardRev() string      { return "" }
func (e *EsptoolIdentifier) HasCachedIdentity() bool   { return e.serial != "" }

func (e *EsptoolIdentifier) ReadHardwareIDs() station.HardwareIDs {
	return station.HardwareIDs{
		ChipUID:     e.mac,
		Serial:      e.serial,
		ChipFamily:  "ESP32-S3",
		ChipVariant: "XIAO",
	}
}
