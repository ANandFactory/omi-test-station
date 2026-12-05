package station

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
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
	if runtime.GOOS == "windows" {
		if port := detectWindowsUART(); port != "" {
			return port, nil
		}
	}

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
		return "", fmt.Errorf("multiple serial ports found, specify --uart:\n  %s", strings.Join(ports, "\n  "))
	}

	return "", fmt.Errorf("no serial ports found — is the USB cable connected?")
}

var comPortRe = regexp.MustCompile(`\(COM(\d+)\)`)

// detectWindowsUART queries WMI for USB-serial adapters.
// Prefers dedicated UART adapters (FTDI, CP210x, CH340) over J-Link CDC
// because J-Link CDC shares USB state with the debug probe, causing
// nrfutil flash timeouts after UART sessions.
func detectWindowsUART() string {
	out, err := exec.Command("powershell", "-NoProfile", "-Command",
		`Get-CimInstance Win32_PnPEntity | Where-Object { $_.Name -match 'COM\d' -and ($_.DeviceID -match 'VID_0403' -or $_.DeviceID -match 'VID_10C4' -or $_.DeviceID -match 'VID_1A86' -or $_.DeviceID -match 'VID_1366') } | ForEach-Object { "$($_.Name)|$($_.DeviceID)" }`).Output()
	if err != nil {
		return ""
	}
	var jlinkPort string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		line = strings.TrimSpace(line)
		m := comPortRe.FindStringSubmatch(line)
		if len(m) <= 1 {
			continue
		}
		port := "COM" + m[1]
		parts := strings.SplitN(line, "|", 2)
		devID := ""
		if len(parts) == 2 {
			devID = parts[1]
		}
		if strings.Contains(devID, "VID_1366") {
			if jlinkPort == "" {
				jlinkPort = port
			}
			continue
		}
		return port
	}
	return jlinkPort
}
