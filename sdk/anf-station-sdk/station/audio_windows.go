package station

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

var winmm = syscall.NewLazyDLL("winmm.dll")
var procPlaySound = winmm.NewProc("PlaySoundW")

var kernel32 = syscall.NewLazyDLL("kernel32.dll")
var procProcessIdToSessionId = kernel32.NewProc("ProcessIdToSessionId")

const (
	sndFilename = 0x00020000
	sndAsync    = 0x00000001
	sndPurge    = 0x00000040
)

var (
	winSessionID     uint32
	winSessionIDOnce sync.Once
)

func windowsSessionID() uint32 {
	winSessionIDOnce.Do(func() {
		procProcessIdToSessionId.Call(
			uintptr(os.Getpid()),
			uintptr(unsafe.Pointer(&winSessionID)),
		)
	})
	return winSessionID
}

func windowsPlayWAV(path string) (*exec.Cmd, error) {
	if windowsSessionID() == 0 {
		return windowsPlayWAVViaTask(path)
	}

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
	if windowsSessionID() == 0 {
		windowsStopAudioViaTask()
		return
	}
	procPlaySound.Call(0, 0, sndPurge)
}

const taskNamePlay = "OmiAudioPlay"

func windowsPlayWAVViaTask(path string) (*exec.Cmd, error) {
	windowsStopAudioViaTask()

	absPath, _ := filepath.Abs(path)

	script := fmt.Sprintf(
		"Add-Type -AssemblyName System.Windows.Forms\r\n"+
			"$p = New-Object System.Media.SoundPlayer('%s')\r\n"+
			"$p.PlaySync()\r\n",
		strings.ReplaceAll(absPath, "'", "''"),
	)

	scriptPath := filepath.Join(os.TempDir(), "omi_play.ps1")
	if err := os.WriteFile(scriptPath, []byte(script), 0644); err != nil {
		return nil, fmt.Errorf("write play script: %w", err)
	}

	exec.Command("schtasks", "/Delete", "/TN", taskNamePlay, "/F").Run()

	user := os.Getenv("USERNAME")
	if user == "" {
		user = os.Getenv("USER")
	}

	out, err := exec.Command("schtasks", "/Create", "/TN", taskNamePlay,
		"/TR", fmt.Sprintf(`powershell.exe -ExecutionPolicy Bypass -WindowStyle Hidden -File "%s"`, scriptPath),
		"/SC", "ONCE", "/ST", "00:00", "/F", "/IT", "/RU", user,
	).CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("create audio task: %w (%s)", err, strings.TrimSpace(string(out)))
	}

	if err := exec.Command("schtasks", "/Run", "/TN", taskNamePlay).Run(); err != nil {
		return nil, fmt.Errorf("run audio task: %w", err)
	}

	cmd := exec.Command("cmd", "/c", "rem")
	return cmd, nil
}

func windowsStopAudioViaTask() {
	exec.Command("schtasks", "/End", "/TN", taskNamePlay).Run()
	exec.Command("schtasks", "/Delete", "/TN", taskNamePlay, "/F").Run()
}

func windowsSetVolume(pct int) {
	if windowsSessionID() == 0 {
		fmt.Printf("  [audio] Session 0 detected — setting volume via interactive session\n")
		windowsSetVolumeViaTask(pct)
		return
	}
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

func windowsSetVolumeViaTask(pct int) {
	presses := pct / 2

	helperScript := fmt.Sprintf(
		"Add-Type -MemberDefinition '[DllImport(\"user32.dll\")] public static extern void keybd_event(byte bVk, byte bScan, uint dwFlags, uint dwExtraInfo);' -Name VK -Namespace Win32\r\n"+
			"for ($i=0; $i -lt 50; $i++) { [Win32.VK]::keybd_event(0xAE,0,0,0); [Win32.VK]::keybd_event(0xAE,0,2,0); Start-Sleep -Milliseconds 20 }\r\n"+
			"for ($i=0; $i -lt %d; $i++) { [Win32.VK]::keybd_event(0xAF,0,0,0); [Win32.VK]::keybd_event(0xAF,0,2,0); Start-Sleep -Milliseconds 20 }\r\n",
		presses,
	)

	scriptPath := filepath.Join(os.TempDir(), "omi_volume.ps1")
	if err := os.WriteFile(scriptPath, []byte(helperScript), 0644); err != nil {
		return
	}

	taskName := "OmiSetVolume"
	exec.Command("schtasks", "/Delete", "/TN", taskName, "/F").Run()

	user := os.Getenv("USERNAME")
	if user == "" {
		user = os.Getenv("USER")
	}

	exec.Command("schtasks", "/Create", "/TN", taskName,
		"/TR", fmt.Sprintf(`powershell.exe -ExecutionPolicy Bypass -WindowStyle Hidden -File "%s"`, scriptPath),
		"/SC", "ONCE", "/ST", "00:00", "/F", "/IT", "/RU", user,
	).Run()

	exec.Command("schtasks", "/Run", "/TN", taskName).Run()

	// Wait for the key presses to complete: (50+presses) * 20ms + margin
	wait := time.Duration(50+presses) * 25 * time.Millisecond
	if wait < 2*time.Second {
		wait = 2 * time.Second
	}
	time.Sleep(wait)

	exec.Command("schtasks", "/Delete", "/TN", taskName, "/F").Run()
}
