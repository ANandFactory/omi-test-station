package station

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

type AudioPlayback struct {
	WAV  []byte
	Name string
}

type AudioPlayer struct {
	cmd     *exec.Cmd
	tmpFile string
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

	exec.Command("SwitchAudioSource", "-s", "Mac mini Speakers").Run()
	time.Sleep(200 * time.Millisecond)

	cmd := exec.Command("afplay", wavPath)
	if err := cmd.Start(); err != nil {
		os.RemoveAll(tmpDir)
		return nil, fmt.Errorf("start afplay: %w", err)
	}

	return &AudioPlayer{cmd: cmd, tmpFile: tmpDir}, nil
}

func (p *AudioPlayer) Stop() {
	if p == nil {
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
