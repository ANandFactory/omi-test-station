//go:build !windows

package station

import (
	"fmt"
	"os/exec"
)

func windowsPlayWAV(path string) (*exec.Cmd, error) {
	return nil, fmt.Errorf("windowsPlayWAV called on non-Windows")
}

func windowsStopAudio() {}

func windowsSetVolume(pct int) {}
