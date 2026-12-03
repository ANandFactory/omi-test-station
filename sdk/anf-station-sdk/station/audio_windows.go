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
	ps := fmt.Sprintf(`Add-Type -TypeDefinition @"`+"\n"+
		`using System; using System.Runtime.InteropServices;`+"\n"+
		`[Guid("5CDF2C82-841E-4546-9722-0CF74078229A"), InterfaceType(ComInterfaceType.InterfaceIsIUnknown)]`+"\n"+
		`public interface IAudioEndpointVolume {`+"\n"+
		`  int NotImpl1(); int NotImpl2(); int NotImpl3(); int NotImpl4();`+"\n"+
		`  int SetMasterVolumeLevelScalar(float fLevel, Guid pguidEventContext);`+"\n"+
		`  int NotImpl5();`+"\n"+
		`  int GetMasterVolumeLevelScalar(out float pfLevel);`+"\n"+
		`  int SetMute([MarshalAs(UnmanagedType.Bool)] bool bMute, Guid pguidEventContext);`+"\n"+
		`  int GetMute(out bool pbMute);`+"\n"+
		`}`+"\n"+
		`[Guid("D666063F-1587-4E43-81F1-B948E807363F"), InterfaceType(ComInterfaceType.InterfaceIsIUnknown)]`+"\n"+
		`public interface IMMDevice {`+"\n"+
		`  int Activate(ref Guid iid, int dwClsCtx, IntPtr pActivationParams, [MarshalAs(UnmanagedType.IUnknown)] out object ppInterface);`+"\n"+
		`}`+"\n"+
		`[Guid("A95664D2-9614-4F35-A746-DE8DB63617E6"), InterfaceType(ComInterfaceType.InterfaceIsIUnknown)]`+"\n"+
		`public interface IMMDeviceEnumerator {`+"\n"+
		`  int GetDefaultAudioEndpoint(int dataFlow, int role, out IMMDevice ppDevice);`+"\n"+
		`}`+"\n"+
		`[ComImport, Guid("BCDE0395-E52F-467C-8E3D-C4579291692E")] public class MMDeviceEnumerator {}`+"\n"+
		`"@`+"\n"+
		`$enum = New-Object MMDeviceEnumerator; $dev = $null`+"\n"+
		`$enum.GetDefaultAudioEndpoint(0, 1, [ref]$dev)`+"\n"+
		`$iid = [Guid]'5CDF2C82-841E-4546-9722-0CF74078229A'; $obj = $null`+"\n"+
		`$dev.Activate([ref]$iid, 1, [IntPtr]::Zero, [ref]$obj)`+"\n"+
		`$vol = [IAudioEndpointVolume]$obj`+"\n"+
		`$vol.SetMasterVolumeLevelScalar(%s, [Guid]::Empty)`+"\n"+
		`$vol.SetMute($false, [Guid]::Empty)`,
		fmt.Sprintf("%.2f", float64(pct)/100.0))
	exec.Command("powershell", "-c", ps).Run()
}
