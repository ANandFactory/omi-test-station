package station

import (
	"os/exec"
	"runtime"
	"strings"
)

func osVersion() string {
	switch runtime.GOOS {
	case "darwin":
		out, err := exec.Command("sw_vers", "-productVersion").Output()
		if err == nil {
			return strings.TrimSpace(string(out))
		}
	case "windows":
		out, err := exec.Command("cmd", "/c", "ver").Output()
		if err == nil {
			s := strings.TrimSpace(string(out))
			if i := strings.Index(s, "["); i >= 0 {
				s = strings.Trim(s[i:], "[]")
			}
			return s
		}
	case "linux":
		out, err := exec.Command("uname", "-r").Output()
		if err == nil {
			return strings.TrimSpace(string(out))
		}
	}
	return runtime.GOOS
}
