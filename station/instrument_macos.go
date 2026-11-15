package station

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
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
	if _, err := exec.LookPath("afplay"); err != nil {
		return fmt.Errorf("afplay not found — should be built into macOS")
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
	exec.Command("SwitchAudioSource", "-s", "Mac mini Speakers").Run()
	a.cmd = exec.Command("afplay", path)
	if err := a.cmd.Start(); err != nil {
		return fmt.Errorf("afplay %s: %w", filepath.Base(path), err)
	}
	return nil
}

func (a *MacAudioOutput) PlayTone(freqHz int, durationMs int) error {
	if _, err := exec.LookPath("sox"); err != nil {
		return fmt.Errorf("sox not found — install via: brew install sox")
	}
	a.Stop()
	durSec := fmt.Sprintf("%.3f", float64(durationMs)/1000.0)
	a.cmd = exec.Command("sox", "-n", "-d",
		"synth", durSec, "sine", fmt.Sprintf("%d", freqHz),
		"gain", "-10")
	if err := a.cmd.Start(); err != nil {
		return fmt.Errorf("sox tone %dHz: %w", freqHz, err)
	}
	return nil
}

func (a *MacAudioOutput) Stop() error {
	if a.cmd != nil && a.cmd.Process != nil {
		a.cmd.Process.Kill()
		a.cmd = nil
	}
	return nil
}

// HumanActuator prompts a human operator to perform physical actions.
type HumanActuator struct {
	open bool
}

func NewHumanActuator() *HumanActuator {
	return &HumanActuator{}
}

func (h *HumanActuator) Name() string { return "human-actuator" }

func (h *HumanActuator) Open(ctx context.Context) error {
	h.open = true
	return nil
}

func (h *HumanActuator) Close() error {
	h.open = false
	return nil
}

func (h *HumanActuator) IsOpen() bool { return h.open }

func (h *HumanActuator) PressButton(name string) error {
	fmt.Printf("\n>>> ACTION REQUIRED: Press the %s button, then press Enter... ", strings.ToUpper(name))
	var input string
	fmt.Scanln(&input)
	return nil
}

func (h *HumanActuator) HoldButton(name string, durationMs int) error {
	fmt.Printf("\n>>> ACTION REQUIRED: Press and hold the %s button for %dms, then press Enter... ",
		strings.ToUpper(name), durationMs)
	var input string
	fmt.Scanln(&input)
	return nil
}

func (h *HumanActuator) Release(name string) error {
	fmt.Printf("\n>>> ACTION REQUIRED: Release the %s button, then press Enter... ", strings.ToUpper(name))
	var input string
	fmt.Scanln(&input)
	return nil
}

// MacBLEHost implements BLEHost using bleak (Python) on macOS.
type MacBLEHost struct {
	open bool
}

func NewMacBLEHost() *MacBLEHost {
	return &MacBLEHost{}
}

func (b *MacBLEHost) Name() string { return "mac-ble:bleak" }

func (b *MacBLEHost) Open(ctx context.Context) error {
	if b.open {
		return nil
	}
	out, err := exec.Command("python3", "-c", "import bleak").CombinedOutput()
	if err != nil {
		return fmt.Errorf("bleak not available: %w\n%s\nInstall: pip3 install bleak", err, out)
	}
	b.open = true
	return nil
}

func (b *MacBLEHost) Close() error {
	b.open = false
	return nil
}

func (b *MacBLEHost) IsOpen() bool { return b.open }

func (b *MacBLEHost) Scan(ctx context.Context, timeout int) ([]BLEDevice, error) {
	script := fmt.Sprintf(`
import asyncio, json
from bleak import BleakScanner
async def scan():
    devs = await BleakScanner.discover(timeout=%d)
    return [{"address": d.address, "name": d.name or "", "rssi": d.rssi} for d in devs]
print(json.dumps(asyncio.run(scan())))
`, timeout)
	out, err := exec.CommandContext(ctx, "python3", "-I", "-c", script).CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("BLE scan: %w\n%s", err, out)
	}
	var raw []struct {
		Address string `json:"address"`
		Name    string `json:"name"`
		RSSI    int    `json:"rssi"`
	}
	if err := jsonUnmarshal(out, &raw); err != nil {
		return nil, fmt.Errorf("parse scan results: %w", err)
	}
	devices := make([]BLEDevice, len(raw))
	for i, r := range raw {
		devices[i] = BLEDevice{Address: r.Address, Name: r.Name, RSSI: r.RSSI}
	}
	return devices, nil
}

func (b *MacBLEHost) Connect(ctx context.Context, addr string) (BLEConnection, error) {
	return nil, fmt.Errorf("MacBLEHost.Connect: use system test Python scripts for GATT operations")
}

// NewMacInstrumentSet creates a full instrument set for Config A (Mac Mini + J-Link).
func NewMacInstrumentSet(jlinkSerial string, baud int, cameraDevice string) *InstrumentSet {
	set := NewJLinkInstrumentSet(jlinkSerial, baud)
	set.BLE = NewMacBLEHost()
	set.Audio = NewMacAudioOutput()
	set.Camera = NewMacCamera(cameraDevice)
	set.Actuator = NewHumanActuator()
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
