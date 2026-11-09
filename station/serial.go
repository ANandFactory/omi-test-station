package station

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

	for _, p := range ports {
		lower := strings.ToLower(p)
		if strings.Contains(lower, "usbmodem") || strings.Contains(lower, "jlink") {
			return p, nil
		}
	}

	if len(ports) == 1 {
		return ports[0], nil
	}

	if len(ports) > 1 {
		if probes, err := ListJLinksWithPorts(); err == nil && len(probes) == 1 && probes[0].UARTPort != "(no UART)" {
			return probes[0].UARTPort, nil
		}
		return "", fmt.Errorf("multiple serial ports found, specify --uart:\n  %s", strings.Join(ports, "\n  "))
	}

	return "", fmt.Errorf("no serial ports found — is the J-Link USB cable connected?")
}
