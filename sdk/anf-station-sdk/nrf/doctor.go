package nrf

import (
	"fmt"
	"os/exec"
	"strings"
)

type DoctorCheck struct {
	Name   string
	Detail string
	Status int // 0=OK, 1=WARN, 2=FAIL, 3=SKIP
}

func CheckNrfjprogInstalled() DoctorCheck {
	path, err := exec.LookPath("nrfjprog")
	if err != nil {
		return DoctorCheck{"nrfjprog", "NOT FOUND -- install Nordic nRF Command Line Tools v10.24+", 2}
	}
	out, err := exec.Command("nrfjprog", "--version").Output()
	if err != nil {
		return DoctorCheck{"nrfjprog", fmt.Sprintf("found at %s but --version failed", path), 1}
	}
	ver := strings.TrimSpace(strings.Split(string(out), "\n")[0])
	return DoctorCheck{"nrfjprog", ver, 0}
}

func CheckNrfutilInstalled() DoctorCheck {
	path, err := exec.LookPath("nrfutil")
	if err != nil {
		return DoctorCheck{"nrfutil", "NOT FOUND -- see https://www.nordicsemi.com/Products/Development-tools/nRF-Util", 2}
	}
	out, err := exec.Command("nrfutil", "--version").Output()
	if err != nil {
		return DoctorCheck{"nrfutil", fmt.Sprintf("found at %s but --version failed", path), 1}
	}
	ver := strings.TrimSpace(strings.Split(string(out), "\n")[0])
	return DoctorCheck{"nrfutil", ver, 0}
}

func CheckJLinkProbe() DoctorCheck {
	if _, err := exec.LookPath("nrfjprog"); err != nil {
		return DoctorCheck{"J-Link probe", "skipped (nrfjprog not installed)", 1}
	}
	out, err := exec.Command("nrfjprog", "--ids").Output()
	if err != nil {
		return DoctorCheck{"J-Link probe", "nrfjprog --ids failed -- is J-Link driver installed?", 2}
	}
	var probes []string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			probes = append(probes, line)
		}
	}
	if len(probes) == 0 {
		return DoctorCheck{"J-Link probe", "no probes detected -- is the USB cable connected?", 2}
	}
	if len(probes) == 1 {
		return DoctorCheck{"J-Link probe", fmt.Sprintf("S/N %s", probes[0]), 0}
	}
	return DoctorCheck{"J-Link probe", fmt.Sprintf("%d probes: %s", len(probes), strings.Join(probes, ", ")), 1}
}

func CheckUARTPort() DoctorCheck {
	probes, err := ListJLinksWithPorts()
	if err == nil && len(probes) == 1 {
		return DoctorCheck{"UART port", fmt.Sprintf("%s (via J-Link %s)", probes[0].UARTPort, probes[0].Serial), 0}
	}
	port, err := AutoDetectUART()
	if err != nil {
		return DoctorCheck{"UART port", fmt.Sprintf("auto-detect failed: %v", err), 2}
	}
	return DoctorCheck{"UART port", fmt.Sprintf("%s (auto-detected)", port), 0}
}

func RunDoctorChecks() []DoctorCheck {
	return []DoctorCheck{
		CheckNrfjprogInstalled(),
		CheckNrfutilInstalled(),
		CheckJLinkProbe(),
		CheckUARTPort(),
	}
}
