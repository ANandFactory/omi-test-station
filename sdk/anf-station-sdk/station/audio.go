package station

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"
)

type AudioPlayback struct {
	WAV  []byte
	Name string
}

type AudioPlayer struct {
	cmd        *exec.Cmd
	tmpFile    string
	instrument AudioOutput
}

func StartAudio(ap AudioPlayback) (*AudioPlayer, error) {
	tmpDir, err := os.MkdirTemp("", "omi-audio-*")
	if err != nil {
		return nil, fmt.Errorf("create temp dir: %w", err)
	}

	wavPath := filepath.Join(tmpDir, ap.Name)
	if err := os.WriteFile(wavPath, ap.WAV, 0644); err != nil {
		os.RemoveAll(tmpDir)
		return nil, fmt.Errorf("write WAV: %w", err)
	}

	cmd, err := platformPlayWAV(wavPath)
	if err != nil {
		os.RemoveAll(tmpDir)
		return nil, err
	}

	return &AudioPlayer{cmd: cmd, tmpFile: tmpDir}, nil
}

func platformPlayWAV(path string) (*exec.Cmd, error) {
	switch runtime.GOOS {
	case "darwin":
		exec.Command("SwitchAudioSource", "-s", "Mac mini Speakers").Run()
		time.Sleep(200 * time.Millisecond)
		cmd := exec.Command("afplay", path)
		if err := cmd.Start(); err != nil {
			return nil, fmt.Errorf("start afplay: %w", err)
		}
		return cmd, nil
	case "linux":
		cmd := exec.Command("aplay", path)
		if err := cmd.Start(); err != nil {
			return nil, fmt.Errorf("start aplay: %w", err)
		}
		return cmd, nil
	case "windows":
		cmd := exec.Command("powershell", "-c",
			fmt.Sprintf(`(New-Object Media.SoundPlayer '%s').PlaySync()`, path))
		if err := cmd.Start(); err != nil {
			return nil, fmt.Errorf("start powershell audio: %w", err)
		}
		return cmd, nil
	default:
		return nil, fmt.Errorf("audio playback not supported on %s", runtime.GOOS)
	}
}

func SetSystemVolume(pct int) {
	switch runtime.GOOS {
	case "darwin":
		exec.Command("osascript", "-e", fmt.Sprintf("set volume output volume %d", pct)).Run()
	case "linux":
		exec.Command("amixer", "sset", "Master", fmt.Sprintf("%d%%", pct)).Run()
	case "windows":
		ps := fmt.Sprintf(`Set-AudioDevice -PlaybackVolume %d 2>$null; `+
			`if ($?) { exit 0 }; `+
			`# Fallback: use waveOutSetVolume via Add-Type`+"\n"+
			`Add-Type @'`+"\n"+
			`using System; using System.Runtime.InteropServices;`+"\n"+
			`public class WinAudio { [DllImport("winmm.dll")] public static extern int waveOutSetVolume(IntPtr h, uint v); }`+"\n"+
			`'@`+"\n"+
			`$v = [uint32]([math]::Round(%d * 65535 / 100)); `+
			`[WinAudio]::waveOutSetVolume([IntPtr]::Zero, $v -bor ($v -shl 16))`,
			pct, pct)
		exec.Command("powershell", "-c", ps).Run()
	}
}

func (p *AudioPlayer) Stop() {
	if p == nil {
		return
	}
	if p.instrument != nil {
		p.instrument.Stop()
		if p.tmpFile != "" {
			os.RemoveAll(p.tmpFile)
		}
		return
	}
	if p.cmd != nil && p.cmd.Process != nil {
		p.cmd.Process.Kill()
		p.cmd.Wait()
	}
	if p.tmpFile != "" {
		os.RemoveAll(p.tmpFile)
	}
}

// StartAudioWithInstrument plays audio through an AudioOutput instrument if available,
// falling back to the direct afplay path.
func StartAudioWithInstrument(ap AudioPlayback, audio AudioOutput) (*AudioPlayer, error) {
	if audio == nil {
		return StartAudio(ap)
	}

	tmpDir, err := os.MkdirTemp("", "omi-audio-*")
	if err != nil {
		return nil, fmt.Errorf("create temp dir: %w", err)
	}

	wavPath := filepath.Join(tmpDir, ap.Name)
	if err := os.WriteFile(wavPath, ap.WAV, 0644); err != nil {
		os.RemoveAll(tmpDir)
		return nil, fmt.Errorf("write WAV: %w", err)
	}

	if err := audio.PlayFile(wavPath); err != nil {
		os.RemoveAll(tmpDir)
		return nil, fmt.Errorf("instrument play: %w", err)
	}

	return &AudioPlayer{instrument: audio, tmpFile: tmpDir}, nil
}
