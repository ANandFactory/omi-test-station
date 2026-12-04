package station

import (
	"fmt"
	"os/exec"
	"runtime"
	"strings"
)

func CheckNrfutilDoctor() {
	path, err := exec.LookPath("nrfutil")
	if err != nil {
		fmt.Println("  [FAIL] nrfutil: NOT FOUND")
		fmt.Println("         Install nrfutil v9:")
		switch runtime.GOOS {
		case "windows":
			fmt.Println("         https://www.nordicsemi.com/Products/Development-tools/nRF-Util")
			fmt.Println("         Download nrfutil.exe, add to PATH, then: nrfutil install device")
		case "darwin":
			fmt.Println("         brew install --cask nrfutil && nrfutil install device")
		default:
			fmt.Println("         https://www.nordicsemi.com/Products/Development-tools/nRF-Util")
			fmt.Println("         Then: nrfutil install device")
		}
		return
	}
	out, err := exec.Command(path, "--version").Output()
	if err != nil {
		fmt.Printf("  [FAIL] nrfutil: found at %s but cannot run\n", path)
		return
	}
	ver := strings.TrimSpace(strings.Split(string(out), "\n")[0])
	fmt.Printf("  [OK]   nrfutil: %s\n", ver)
}

func CheckPython() {
	path := FindPython()
	out, err := exec.Command(path, "--version").Output()
	if err != nil {
		fmt.Println("  [FAIL] python: NOT FOUND")
		fmt.Println("         Install Python 3.10+:")
		switch runtime.GOOS {
		case "windows":
			fmt.Println("         https://www.python.org/downloads/")
			fmt.Println("         IMPORTANT: Check 'Add Python to PATH' during install.")
		case "darwin":
			fmt.Println("         brew install python3")
		default:
			fmt.Println("         sudo apt install python3 python3-pip")
		}
		return
	}
	ver := strings.TrimSpace(string(out))
	resolved, _ := exec.LookPath(path)
	if resolved == "" {
		resolved = path
	}
	fmt.Printf("  [OK]   python: %s (%s)\n", ver, resolved)

	pkgs := []string{"bleak", "pyserial"}
	missing := checkPipPackages(path, pkgs)
	if len(missing) > 0 {
		fmt.Printf("  [WARN] Missing pip packages: %s\n", strings.Join(missing, ", "))
		fmt.Printf("         Install: %s -m pip install %s\n", path, strings.Join(missing, " "))
	}
}

func checkPipPackages(python string, pkgs []string) []string {
	script := "import importlib.metadata as m\nfor p in ['" +
		strings.Join(pkgs, "','") +
		"']:\n try:\n  m.version(p)\n except: print(p)"
	out, err := exec.Command(python, "-Ic", script).Output()
	if err != nil {
		return pkgs
	}
	var missing []string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			missing = append(missing, line)
		}
	}
	return missing
}

func CheckJLink() {
	_, lookErr := exec.LookPath("nrfjprog")
	if lookErr != nil {
		fmt.Println("  [WARN] J-Link check skipped (nrfjprog not installed)")
		return
	}
	out, err := exec.Command("nrfjprog", "--ids").Output()
	if err != nil {
		fmt.Println("  [WARN] nrfjprog --ids failed (J-Link driver may need install)")
		return
	}
	probes := strings.TrimSpace(string(out))
	if probes == "" {
		fmt.Println("  [WARN] No J-Link probes detected (is one connected via USB?)")
		return
	}
	for _, line := range strings.Split(probes, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			fmt.Printf("  [OK]   J-Link probe: %s\n", line)
		}
	}
}
