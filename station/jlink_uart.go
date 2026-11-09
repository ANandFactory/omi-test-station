package station

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

type JLinkInfo struct {
	Serial   string
	UARTPort string
}

func ResolveJLinkUART(serial string) (string, error) {
	switch runtime.GOOS {
	case "linux":
		return resolveJLinkUARTLinux(serial)
	case "darwin":
		return resolveJLinkUARTDarwin(serial)
	case "windows":
		return resolveJLinkUARTWindows(serial)
	default:
		return "", fmt.Errorf("J-Link UART resolution not supported on %s — use --uart", runtime.GOOS)
	}
}

func resolveJLinkUARTLinux(serial string) (string, error) {
	base := "/sys/bus/usb/devices"
	entries, err := os.ReadDir(base)
	if err != nil {
		return "", fmt.Errorf("read %s: %w", base, err)
	}

	for _, e := range entries {
		serialPath := filepath.Join(base, e.Name(), "serial")
		data, err := os.ReadFile(serialPath)
		if err != nil {
			continue
		}
		if strings.TrimSpace(string(data)) != serial {
			continue
		}

		devPath := filepath.Join(base, e.Name())
		ttyPort, err := findTTYUnder(devPath)
		if err == nil {
			return "/dev/" + ttyPort, nil
		}

		children, _ := filepath.Glob(devPath + "/" + e.Name() + "*/tty/tty*")
		if len(children) > 0 {
			return "/dev/" + filepath.Base(children[0]), nil
		}

		return "", fmt.Errorf("J-Link %s found at %s but has no UART port (VCOM may be disabled in J-Link config)", serial, devPath)
	}

	return "", fmt.Errorf("J-Link %s not found in /sys/bus/usb/devices", serial)
}

func findTTYUnder(dir string) (string, error) {
	matches, _ := filepath.Glob(dir + "/*/tty/ttyACM*")
	if len(matches) > 0 {
		return filepath.Base(matches[0]), nil
	}
	matches, _ = filepath.Glob(dir + "/*/tty/ttyUSB*")
	if len(matches) > 0 {
		return filepath.Base(matches[0]), nil
	}
	matches, _ = filepath.Glob(dir + "/*/*/tty/ttyACM*")
	if len(matches) > 0 {
		return filepath.Base(matches[0]), nil
	}
	return "", fmt.Errorf("no tty device found under %s", dir)
}

func resolveJLinkUARTDarwin(serial string) (string, error) {
	out, err := exec.Command("ioreg", "-r", "-c", "IOUSBHostDevice", "-l").Output()
	if err != nil {
		return "", fmt.Errorf("ioreg: %w", err)
	}

	paddedSerial := serial
	if len(serial) < 12 {
		paddedSerial = strings.Repeat("0", 12-len(serial)) + serial
	}

	lines := strings.Split(string(out), "\n")
	inJLink := false
	depth := 0
	calloutPort := ""

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)

		if strings.Contains(trimmed, `"USB Serial Number"`) {
			if strings.Contains(trimmed, `= "`+serial+`"`) || strings.Contains(trimmed, `= "`+paddedSerial+`"`) {
				inJLink = true
				depth = 0
				continue
			}
		}

		if inJLink {
			if strings.Contains(trimmed, "{") {
				depth++
			}
			if strings.Contains(trimmed, "}") {
				depth--
				if depth < -1 {
					break
				}
			}

			if strings.Contains(trimmed, `"IOCalloutDevice"`) {
				parts := strings.SplitN(trimmed, `= "`, 2)
				if len(parts) == 2 {
					port := strings.TrimSuffix(parts[1], `"`)
					return port, nil
				}
			}
			if calloutPort == "" && strings.Contains(trimmed, `"IODialinDevice"`) {
				parts := strings.SplitN(trimmed, `= "`, 2)
				if len(parts) == 2 {
					calloutPort = strings.TrimSuffix(parts[1], `"`)
				}
			}
		}
	}

	if calloutPort != "" {
		return calloutPort, nil
	}

	if inJLink {
		return "", fmt.Errorf("J-Link %s found but has no UART port (VCOM may be disabled in J-Link config)", serial)
	}

	for _, pat := range []string{serial, paddedSerial} {
		ports, _ := filepath.Glob("/dev/cu.usbmodem*" + pat + "*")
		if len(ports) > 0 {
			return ports[0], nil
		}
	}

	return "", fmt.Errorf("J-Link %s not found via ioreg — is it connected?", serial)
}

func resolveJLinkUARTWindows(serial string) (string, error) {
	psCmd := fmt.Sprintf(
		`Get-CimInstance Win32_PnPEntity | Where-Object { $_.DeviceID -like '*%s*' -and $_.Name -match 'COM\d+' } | ForEach-Object { if ($_.Name -match '(COM\d+)') { $Matches[1] } }`,
		serial,
	)
	out, err := exec.Command("powershell", "-NoProfile", "-Command", psCmd).Output()
	if err != nil {
		return resolveJLinkUARTWindowsWMIC(serial)
	}

	port := strings.TrimSpace(string(out))
	if port != "" {
		return port, nil
	}

	return resolveJLinkUARTWindowsWMIC(serial)
}

func resolveJLinkUARTWindowsWMIC(serial string) (string, error) {
	out, err := exec.Command("wmic", "path", "Win32_SerialPort", "get", "DeviceID,PNPDeviceID", "/format:csv").Output()
	if err != nil {
		return "", fmt.Errorf("wmic query failed: %w — use --uart to specify COM port manually", err)
	}

	for _, line := range strings.Split(string(out), "\n") {
		if strings.Contains(line, serial) {
			fields := strings.Split(line, ",")
			if len(fields) >= 2 {
				port := strings.TrimSpace(fields[1])
				if strings.HasPrefix(port, "COM") {
					return port, nil
				}
			}
		}
	}

	return "", fmt.Errorf("J-Link %s not found — is it connected? Use --uart to specify COM port manually", serial)
}

func ListJLinksWithPorts() ([]JLinkInfo, error) {
	out, err := exec.Command("nrfjprog", "--ids").Output()
	if err != nil {
		return nil, fmt.Errorf("nrfjprog --ids: %w", err)
	}

	var probes []JLinkInfo
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		serial := strings.TrimSpace(line)
		if serial == "" {
			continue
		}
		port, err := ResolveJLinkUART(serial)
		if err != nil {
			port = "(no UART)"
		}
		probes = append(probes, JLinkInfo{Serial: serial, UARTPort: port})
	}
	return probes, nil
}
