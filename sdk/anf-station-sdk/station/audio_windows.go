package station

import (
	"fmt"
	"os/exec"
	"syscall"
	"unsafe"
)

var winmm = syscall.NewLazyDLL("winmm.dll")
var procPlaySound = winmm.NewProc("PlaySoundW")

const (
	sndFilename = 0x00020000
	sndAsync    = 0x00000001
	sndPurge    = 0x00000040
)

func windowsPlayWAV(path string) (*exec.Cmd, error) {
	pathW, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, fmt.Errorf("invalid path: %w", err)
	}

	r, _, callErr := procPlaySound.Call(
		uintptr(unsafe.Pointer(pathW)),
		0,
		sndFilename|sndAsync,
	)
	if r == 0 {
		return nil, fmt.Errorf("PlaySound failed: %v", callErr)
	}

	cmd := exec.Command("cmd", "/c", "rem")
	return cmd, nil
}

func windowsStopAudio() {
	procPlaySound.Call(0, 0, sndPurge)
}

func windowsSetVolume(pct int) {
	ps := fmt.Sprintf(`Set-AudioDevice -PlaybackVolume %d 2>$null; `+
		`if ($?) { exit 0 }; `+
		`Add-Type @'`+"\n"+
		`using System; using System.Runtime.InteropServices;`+"\n"+
		`public class WinAudio { [DllImport("winmm.dll")] public static extern int waveOutSetVolume(IntPtr h, uint v); }`+"\n"+
		`'@`+"\n"+
		`$v = [uint32]([math]::Round(%d * 65535 / 100)); `+
		`[WinAudio]::waveOutSetVolume([IntPtr]::Zero, $v -bor ($v -shl 16))`,
		pct, pct)
	exec.Command("powershell", "-c", ps).Run()
}
