package esp32

import (
	"os/exec"
	"strings"
)

type DoctorCheck struct {
	Tool    string
	Found   bool
	Version string
	Detail  string
}

func Doctor() []DoctorCheck {
	var checks []DoctorCheck

	checks = append(checks, checkTool("esptool.py", "esptool.py version"))
	checks = append(checks, checkTool("esptool", "esptool version"))
	checks = append(checks, checkTool("espefuse.py", "espefuse.py version"))

	return checks
}

func checkTool(name, versionCmd string) DoctorCheck {
	path, err := exec.LookPath(name)
	if err != nil {
		return DoctorCheck{Tool: name, Found: false, Detail: "not in PATH"}
	}

	parts := strings.Fields(versionCmd)
	cmd := exec.Command(parts[0], parts[1:]...)
	out, err := cmd.CombinedOutput()
	version := ""
	if err == nil {
		version = strings.TrimSpace(strings.Split(string(out), "\n")[0])
	}

	return DoctorCheck{
		Tool:    name,
		Found:   true,
		Version: version,
		Detail:  path,
	}
}
