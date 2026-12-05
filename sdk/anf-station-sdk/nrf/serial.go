package nrf

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

func CmdPorts() error {
	ports, err := ListSerialPorts()
	if err != nil {
		return err
	}
	if len(ports) == 0 {
		fmt.Println("No serial ports found.")
		return nil
	}
	fmt.Println("Available serial ports:")
	for _, p := range ports {
		fmt.Printf("  %s\n", p)
	}
	return nil
}

func ListSerialPorts() ([]string, error) {
	switch runtime.GOOS {
	case "darwin":
		return globPorts("/dev/cu.usbmodem*", "/dev/cu.usbserial*", "/dev/tty.usbmodem*")
	case "linux":
		return globPorts("/dev/ttyACM*", "/dev/ttyUSB*")
	case "windows":
		return listWindowsCOM()
	default:
		return nil, fmt.Errorf("unsupported OS: %s", runtime.GOOS)
	}
}

func globPorts(patterns ...string) ([]string, error) {
	var ports []string
	for _, pattern := range patterns {
		matches, err := filepath.Glob(pattern)
		if err != nil {
			continue
		}
		ports = append(ports, matches...)
	}
	sort.Strings(ports)
	return ports, nil
}

func listWindowsCOM() ([]string, error) {
	var ports []string
	for i := 1; i <= 256; i++ {
		name := fmt.Sprintf("COM%d", i)
		f, err := os.Open(`\\.\` + name)
		if err == nil {
			f.Close()
			ports = append(ports, name)
		}
	}
	return ports, nil
}

func AutoDetectUART() (string, error) {
	ports, err := ListSerialPorts()
	if err != nil {
		return "", err
	}

	// macOS: prefer usbserial (external FTDI/CH340) over usbmodem (J-Link VCOM)
	for _, p := range ports {
		lower := strings.ToLower(p)
		if strings.Contains(lower, "usbserial") {
			return p, nil
		}
	}
	for _, p := range ports {
		lower := strings.ToLower(p)
		if strings.Contains(lower, "usbmodem") {
			return p, nil
		}
	}

	if len(ports) == 1 {
		return ports[0], nil
	}

	if len(ports) > 1 {
		// Windows: try positive selection — find FTDI/CH340 ports by VID
		if ftdiPorts := ListFTDIPorts(); len(ftdiPorts) == 1 {
			fmt.Printf("  UART auto-detect: found FTDI port %s\n", ftdiPorts[0])
			return ftdiPorts[0], nil
		}

		// Filter to USB-only ports (excludes motherboard COM1/COM2)
		usbPorts := ListUSBCOMPorts()
		jlinkPorts := make(map[string]bool)
		for _, p := range ListJLinkVCOMPorts() {
			jlinkPorts[strings.ToUpper(p)] = true
		}
		if len(jlinkPorts) == 0 {
			if probes, err := ListJLinksWithPorts(); err == nil {
				for _, p := range probes {
					if p.UARTPort != "(no UART)" {
						jlinkPorts[strings.ToUpper(p.UARTPort)] = true
					}
				}
			}
		}

		// Best case: USB ports minus J-Link VCOM
		if len(usbPorts) > 0 && len(jlinkPorts) > 0 {
			var external []string
			for _, p := range usbPorts {
				if !jlinkPorts[strings.ToUpper(p)] {
					external = append(external, p)
				}
			}
			if len(external) == 1 {
				fmt.Printf("  UART auto-detect: USB port %s (excluded J-Link VCOM + motherboard)\n", external[0])
				return external[0], nil
			}
		}

		// Fallback: all ports minus J-Link VCOM
		if len(jlinkPorts) > 0 {
			var external []string
			for _, p := range ports {
				if !jlinkPorts[strings.ToUpper(p)] {
					external = append(external, p)
				}
			}
			if len(external) == 1 {
				return external[0], nil
			}
			if len(external) > 1 {
				return "", fmt.Errorf("multiple non-J-Link serial ports found, specify --uart:\n  %s", strings.Join(external, "\n  "))
			}
		}
		return "", fmt.Errorf("multiple serial ports found, specify --uart:\n  %s", strings.Join(ports, "\n  "))
	}

	return "", fmt.Errorf("no serial ports found — is the J-Link USB cable connected?")
}
