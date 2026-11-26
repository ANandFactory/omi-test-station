package station

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// MacCamera captures images using a USB camera on macOS via imagesnap or ffmpeg.
type MacCamera struct {
	device string
	open   bool
}

func NewMacCamera(device string) *MacCamera {
	return &MacCamera{device: device}
}

func (c *MacCamera) Name() string {
	if c.device != "" {
		return "mac-camera:" + c.device
	}
	return "mac-camera:default"
}

func (c *MacCamera) Open(ctx context.Context) error {
	if c.open {
		return nil
	}
	if _, err := exec.LookPath("imagesnap"); err != nil {
		if _, err := exec.LookPath("ffmpeg"); err != nil {
			return fmt.Errorf("neither imagesnap nor ffmpeg found — install via: brew install imagesnap")
		}
	}
	c.open = true
	return nil
}

func (c *MacCamera) Close() error {
	c.open = false
	return nil
}

func (c *MacCamera) IsOpen() bool { return c.open }

func (c *MacCamera) Capture() (ImageFrame, error) {
	tmp, err := os.CreateTemp("", "omi-capture-*.jpg")
	if err != nil {
		return ImageFrame{}, err
	}
	tmp.Close()
	defer os.Remove(tmp.Name())

	if err := c.CaptureToFile(tmp.Name()); err != nil {
		return ImageFrame{}, err
	}

	data, err := os.ReadFile(tmp.Name())
	if err != nil {
		return ImageFrame{}, err
	}
	return ImageFrame{Format: "jpeg", Data: data}, nil
}

func (c *MacCamera) CaptureToFile(path string) error {
	if _, err := exec.LookPath("imagesnap"); err == nil {
		args := []string{"-w", "0.5", path}
		if c.device != "" {
			args = append([]string{"-d", c.device}, args...)
		}
		out, err := exec.Command("imagesnap", args...).CombinedOutput()
		if err != nil {
			return fmt.Errorf("imagesnap: %w\n%s", err, out)
		}
		return nil
	}

	args := []string{"-f", "avfoundation"}
	if c.device != "" {
		args = append(args, "-i", c.device)
	} else {
		args = append(args, "-i", "0")
	}
	args = append(args, "-frames:v", "1", "-y", path)
	out, err := exec.Command("ffmpeg", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("ffmpeg capture: %w\n%s", err, out)
	}
	return nil
}

// MacAudioOutput plays audio through macOS speakers via afplay.
type MacAudioOutput struct {
	cmd  *exec.Cmd
	open bool
}

func NewMacAudioOutput() *MacAudioOutput {
	return &MacAudioOutput{}
}

func (a *MacAudioOutput) Name() string { return "mac-audio" }

func (a *MacAudioOutput) Open(ctx context.Context) error {
	if a.open {
		return nil
	}
	switch runtime.GOOS {
	case "darwin":
		if _, err := exec.LookPath("afplay"); err != nil {
			return fmt.Errorf("afplay not found — should be built into macOS")
		}
	case "linux":
		if _, err := exec.LookPath("aplay"); err != nil {
			return fmt.Errorf("aplay not found — install via: sudo apt install alsa-utils")
		}
	case "windows":
		if _, err := exec.LookPath("powershell"); err != nil {
			return fmt.Errorf("powershell not found — required for audio on Windows")
		}
	}
	a.open = true
	return nil
}

func (a *MacAudioOutput) Close() error {
	a.Stop()
	a.open = false
	return nil
}

func (a *MacAudioOutput) IsOpen() bool { return a.open }

func (a *MacAudioOutput) PlayFile(path string) error {
	a.Stop()
	cmd, err := platformPlayWAV(path)
	if err != nil {
		return err
	}
	a.cmd = cmd
	return nil
}

func (a *MacAudioOutput) PlayTone(freqHz int, durationMs int) error {
	a.Stop()
	durSec := fmt.Sprintf("%.3f", float64(durationMs)/1000.0)

	if _, err := exec.LookPath("sox"); err == nil {
		a.cmd = exec.Command("sox", "-n", "-d",
			"synth", durSec, "sine", fmt.Sprintf("%d", freqHz),
			"gain", "-10")
		if err := a.cmd.Start(); err != nil {
			return fmt.Errorf("sox tone %dHz: %w", freqHz, err)
		}
		return nil
	}

	if runtime.GOOS == "windows" {
		// PowerShell tone generation — no sox required
		ps := fmt.Sprintf("[console]::Beep(%d, %d)", freqHz, durationMs)
		a.cmd = exec.Command("powershell", "-c", ps)
		if err := a.cmd.Start(); err != nil {
			return fmt.Errorf("powershell tone %dHz: %w", freqHz, err)
		}
		return nil
	}

	return fmt.Errorf("sox not found — install via: brew install sox (macOS/Linux) or choco install sox (Windows)")
}

func (a *MacAudioOutput) Stop() error {
	if a.cmd != nil && a.cmd.Process != nil {
		a.cmd.Process.Kill()
		a.cmd = nil
	}
	return nil
}

// MacBLEHost implements BLEHost using the bleak HTTP bridge on macOS.
// Delegates to BleakBridgeBLEHost which manages the Python bridge process.
type MacBLEHost = BleakBridgeBLEHost

func NewMacBLEHost() *MacBLEHost {
	return NewBleakBridgeBLEHost()
}

// NewMacInstrumentSet creates a full instrument set for Config A (Mac Mini + J-Link).
func NewMacInstrumentSet(jlinkSerial string, baud int, cameraDevice string) *InstrumentSet {
	set := NewJLinkInstrumentSet(jlinkSerial, baud)
	set.BLE = NewMacBLEHost()
	set.Audio = NewMacAudioOutput()
	set.Camera = NewMacCamera(cameraDevice)
	return set
}

func jsonUnmarshal(data []byte, v interface{}) error {
	lines := strings.Split(string(data), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line != "" && (line[0] == '[' || line[0] == '{') {
			return json.Unmarshal([]byte(line), v)
		}
	}
	return fmt.Errorf("no JSON found in output")
}

// WaitForHumanAction prints a prompt and waits for operator confirmation.
func WaitForHumanAction(prompt string) {
	fmt.Printf("\n>>> %s — press Enter to continue... ", prompt)
	var input string
	fmt.Scanln(&input)
	time.Sleep(500 * time.Millisecond)
}
