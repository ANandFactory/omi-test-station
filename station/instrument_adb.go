package station

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	androidTestDir    = "/sdcard/omi-test"
	androidBLEAPIPort = 8585
)

// AndroidAudioOutput plays audio through an Android phone speaker via ADB.
type AndroidAudioOutput struct {
	serial string
	open   bool
}

func NewAndroidAudioOutput(serial string) *AndroidAudioOutput {
	return &AndroidAudioOutput{serial: serial}
}

func (a *AndroidAudioOutput) Name() string { return "android-audio:" + a.adbTarget() }

func (a *AndroidAudioOutput) adbTarget() string {
	if a.serial != "" {
		return a.serial
	}
	return "device"
}

func (a *AndroidAudioOutput) adb(args ...string) *exec.Cmd {
	if a.serial != "" {
		return exec.Command("adb", append([]string{"-s", a.serial}, args...)...)
	}
	return exec.Command("adb", args...)
}

func (a *AndroidAudioOutput) Open(ctx context.Context) error {
	if a.open {
		return nil
	}
	out, err := a.adb("shell", "echo", "ok").CombinedOutput()
	if err != nil {
		return fmt.Errorf("ADB not reachable: %w\n%s", err, out)
	}
	a.adb("shell", "mkdir", "-p", androidTestDir).Run()
	a.open = true
	return nil
}

func (a *AndroidAudioOutput) Close() error {
	a.Stop()
	a.open = false
	return nil
}

func (a *AndroidAudioOutput) IsOpen() bool { return a.open }

func (a *AndroidAudioOutput) PlayFile(path string) error {
	a.Stop()

	name := filepath.Base(path)
	tmpPath := "/data/local/tmp/" + name
	appAudioDir := "/data/data/com.anandfactory.omi/files/audio"
	remotePath := appAudioDir + "/" + name

	if out, err := a.adb("push", path, tmpPath).CombinedOutput(); err != nil {
		return fmt.Errorf("adb push %s: %w\n%s", name, err, out)
	}
	a.adb("shell", "run-as", "com.anandfactory.omi", "mkdir", "-p", appAudioDir).Run()
	a.adb("shell", "run-as", "com.anandfactory.omi", "cp", tmpPath, remotePath).Run()

	a.adb("shell", "settings", "put", "system", "volume_music_speaker", "15").Run()

	body := fmt.Sprintf(`{"path":"%s","loop":true}`, remotePath)
	resp, err := http.Post(
		fmt.Sprintf("http://localhost:%d/audio/play", androidBLEAPIPort),
		"application/json",
		strings.NewReader(body),
	)
	if err != nil {
		return fmt.Errorf("companion audio play: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		respBody, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("companion audio play HTTP %d: %s", resp.StatusCode, respBody)
	}
	return nil
}

func (a *AndroidAudioOutput) PlayTone(freqHz int, durationMs int) error {
	tmpDir, err := os.MkdirTemp("", "omi-tone-*")
	if err != nil {
		return err
	}
	wavPath := filepath.Join(tmpDir, fmt.Sprintf("tone_%dhz.wav", freqHz))
	if err := generateWAV(wavPath, freqHz, durationMs); err != nil {
		os.RemoveAll(tmpDir)
		return err
	}
	err = a.PlayFile(wavPath)
	os.RemoveAll(tmpDir)
	return err
}

func (a *AndroidAudioOutput) Stop() error {
	resp, err := http.Post(
		fmt.Sprintf("http://localhost:%d/audio/stop", androidBLEAPIPort),
		"application/json",
		strings.NewReader("{}"),
	)
	if err == nil {
		resp.Body.Close()
	}
	return nil
}

func generateWAV(path string, freqHz, durationMs int) error {
	sampleRate := 44100
	numSamples := sampleRate * durationMs / 1000
	dataSize := numSamples * 2

	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()

	writeStr := func(s string) { f.Write([]byte(s)) }
	writeU32 := func(v uint32) { f.Write([]byte{byte(v), byte(v >> 8), byte(v >> 16), byte(v >> 24)}) }
	writeU16 := func(v uint16) { f.Write([]byte{byte(v), byte(v >> 8)}) }
	writeI16 := func(v int16) { writeU16(uint16(v)) }

	writeStr("RIFF")
	writeU32(uint32(36 + dataSize))
	writeStr("WAVE")
	writeStr("fmt ")
	writeU32(16)
	writeU16(1) // PCM
	writeU16(1) // mono
	writeU32(uint32(sampleRate))
	writeU32(uint32(sampleRate * 2))
	writeU16(2)  // block align
	writeU16(16) // bits per sample
	writeStr("data")
	writeU32(uint32(dataSize))

	for i := 0; i < numSamples; i++ {
		sample := int16(16383 * math.Sin(2*math.Pi*float64(freqHz)*float64(i)/float64(sampleRate)))
		writeI16(sample)
	}

	return nil
}

// AndroidCamera captures images using the Android phone camera via ADB.
type AndroidCamera struct {
	serial      string
	apiPort     int
	open        bool
	CropPercent int // center crop percentage (0=full frame, 50=center 50%)
}

func NewAndroidCamera(serial string) *AndroidCamera {
	return &AndroidCamera{serial: serial, apiPort: androidBLEAPIPort, CropPercent: 30}
}

func (c *AndroidCamera) Name() string { return "android-camera:" + c.adbTarget() }

func (c *AndroidCamera) adbTarget() string {
	if c.serial != "" {
		return c.serial
	}
	return "device"
}

func (c *AndroidCamera) adb(args ...string) *exec.Cmd {
	if c.serial != "" {
		return exec.Command("adb", append([]string{"-s", c.serial}, args...)...)
	}
	return exec.Command("adb", args...)
}

func (c *AndroidCamera) Open(ctx context.Context) error {
	if c.open {
		return nil
	}
	out, err := c.adb("shell", "echo", "ok").CombinedOutput()
	if err != nil {
		return fmt.Errorf("ADB not reachable: %w\n%s", err, out)
	}
	c.adb("shell", "mkdir", "-p", androidTestDir).Run()
	c.open = true
	return nil
}

func (c *AndroidCamera) Close() error {
	c.open = false
	return nil
}

func (c *AndroidCamera) IsOpen() bool { return c.open }

func (c *AndroidCamera) Capture() (ImageFrame, error) {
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

func (c *AndroidCamera) CaptureToFile(path string) error {
	url := fmt.Sprintf("http://localhost:%d/camera/capture", c.apiPort)
	if c.CropPercent > 0 {
		url += fmt.Sprintf("?crop=%d", c.CropPercent)
	}
	resp, err := http.Get(url)
	if err != nil {
		return fmt.Errorf("companion app not reachable on port %d — camera capture requires the companion app running on the phone: %w", c.apiPort, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("camera capture HTTP %d: %s", resp.StatusCode, body)
	}

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("read capture response: %w", err)
	}

	if err := os.WriteFile(path, data, 0644); err != nil {
		return fmt.Errorf("write capture file: %w", err)
	}
	return nil
}

// AndroidBLEHost provides BLE operations via a companion HTTP API app on the phone.
// The companion app runs an HTTP server on port 8585, port-forwarded via ADB.
//
// Companion app API contract:
//
//	GET  /ble/scan?timeout=<seconds>              → [{"address":"...","name":"...","rssi":-50}]
//	POST /ble/connect    {"address":"XX:XX:..."}   → {"handle":"<id>","mtu":247}
//	POST /ble/disconnect {"handle":"<id>"}         → {"ok":true}
//	GET  /ble/services?handle=<id>                → [{"uuid":"...","characteristics":[...]}]
//	POST /ble/read       {"handle":"<id>","uuid":"..."} → {"data":"<base64>"}
//	POST /ble/write      {"handle":"<id>","uuid":"...","data":"<base64>"} → {"ok":true}
//	POST /ble/notify     {"handle":"<id>","uuid":"..."} → SSE stream of {"data":"<base64>"}
type AndroidBLEHost struct {
	serial  string
	apiPort int
	open    bool
}

func NewAndroidBLEHost(serial string) *AndroidBLEHost {
	return &AndroidBLEHost{serial: serial, apiPort: androidBLEAPIPort}
}

func (b *AndroidBLEHost) Name() string { return "android-ble:" + b.adbTarget() }

func (b *AndroidBLEHost) adbTarget() string {
	if b.serial != "" {
		return b.serial
	}
	return "device"
}

func (b *AndroidBLEHost) adb(args ...string) *exec.Cmd {
	if b.serial != "" {
		return exec.Command("adb", append([]string{"-s", b.serial}, args...)...)
	}
	return exec.Command("adb", args...)
}

func (b *AndroidBLEHost) Open(ctx context.Context) error {
	if b.open {
		return nil
	}

	out, err := b.adb("shell", "echo", "ok").CombinedOutput()
	if err != nil {
		return fmt.Errorf("ADB not reachable: %w\n%s", err, out)
	}

	b.adb("forward", fmt.Sprintf("tcp:%d", b.apiPort), fmt.Sprintf("tcp:%d", b.apiPort)).Run()

	// Verify companion app is reachable
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get(fmt.Sprintf("http://localhost:%d/health", b.apiPort))
	if err != nil {
		return fmt.Errorf("BLE companion app not reachable on port %d — is the app running? %w", b.apiPort, err)
	}
	resp.Body.Close()

	b.open = true
	return nil
}

func (b *AndroidBLEHost) Close() error {
	if b.open {
		b.adb("forward", "--remove", fmt.Sprintf("tcp:%d", b.apiPort)).Run()
	}
	b.open = false
	return nil
}

func (b *AndroidBLEHost) IsOpen() bool { return b.open }

func (b *AndroidBLEHost) apiURL(path string) string {
	return fmt.Sprintf("http://localhost:%d%s", b.apiPort, path)
}

func (b *AndroidBLEHost) Scan(ctx context.Context, timeout int) ([]BLEDevice, error) {
	url := fmt.Sprintf("%s/ble/scan?timeout=%d", b.apiURL(""), timeout)
	req, _ := http.NewRequestWithContext(ctx, "GET", url, nil)
	client := &http.Client{Timeout: time.Duration(timeout+5) * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("BLE scan: %w", err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("BLE scan HTTP %d: %s", resp.StatusCode, body)
	}

	var raw []struct {
		Address string `json:"address"`
		Name    string `json:"name"`
		RSSI    int    `json:"rssi"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("parse scan: %w", err)
	}

	devices := make([]BLEDevice, len(raw))
	for i, r := range raw {
		devices[i] = BLEDevice{Address: r.Address, Name: r.Name, RSSI: r.RSSI}
	}
	return devices, nil
}

func (b *AndroidBLEHost) Connect(ctx context.Context, addr string) (BLEConnection, error) {
	payload := fmt.Sprintf(`{"address":%q}`, addr)
	req, _ := http.NewRequestWithContext(ctx, "POST", b.apiURL("/ble/connect"), strings.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")

	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("BLE connect %s: %w", addr, err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("BLE connect HTTP %d: %s", resp.StatusCode, body)
	}

	var result struct {
		Handle string `json:"handle"`
		MTU    int    `json:"mtu"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("parse connect: %w", err)
	}

	return &androidBLEConnection{
		host:   b,
		handle: result.Handle,
		mtu:    result.MTU,
	}, nil
}

type androidBLEConnection struct {
	host   *AndroidBLEHost
	handle string
	mtu    int
}

func (c *androidBLEConnection) DiscoverServices() ([]BLEService, error) {
	url := fmt.Sprintf("%s/ble/services?handle=%s", c.host.apiURL(""), c.handle)
	resp, err := http.Get(url)
	if err != nil {
		return nil, fmt.Errorf("discover services: %w", err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	var services []BLEService
	if err := json.Unmarshal(body, &services); err != nil {
		return nil, fmt.Errorf("parse services: %w", err)
	}
	return services, nil
}

func (c *androidBLEConnection) ReadCharacteristic(uuid string) ([]byte, error) {
	payload := fmt.Sprintf(`{"handle":%q,"uuid":%q}`, c.handle, uuid)
	resp, err := http.Post(c.host.apiURL("/ble/read"), "application/json", strings.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", uuid, err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	var result struct {
		Data []byte `json:"data"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("parse read: %w", err)
	}
	return result.Data, nil
}

func (c *androidBLEConnection) WriteCharacteristic(uuid string, data []byte) error {
	payload := fmt.Sprintf(`{"handle":%q,"uuid":%q,"data":%q}`, c.handle, uuid, data)
	resp, err := http.Post(c.host.apiURL("/ble/write"), "application/json", strings.NewReader(payload))
	if err != nil {
		return fmt.Errorf("write %s: %w", uuid, err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("write %s: HTTP %d", uuid, resp.StatusCode)
	}
	return nil
}

func (c *androidBLEConnection) EnableNotifications(uuid string, handler func(data []byte)) error {
	return fmt.Errorf("androidBLEConnection.EnableNotifications: use system test Python scripts")
}

func (c *androidBLEConnection) MTU() int { return c.mtu }

func (c *androidBLEConnection) Disconnect() error {
	payload := fmt.Sprintf(`{"handle":%q}`, c.handle)
	resp, err := http.Post(c.host.apiURL("/ble/disconnect"), "application/json", strings.NewReader(payload))
	if err != nil {
		return fmt.Errorf("disconnect: %w", err)
	}
	resp.Body.Close()
	return nil
}

// NewAndroidInstrumentSet creates an instrument set for Config B (J-Link + Android phone).
func NewAndroidInstrumentSet(jlinkSerial string, baud int, phoneSerial string) *InstrumentSet {
	set := NewJLinkInstrumentSet(jlinkSerial, baud)
	set.BLE = NewAndroidBLEHost(phoneSerial)
	set.Audio = NewAndroidAudioOutput(phoneSerial)
	set.Camera = NewAndroidCamera(phoneSerial)
	set.Actuator = NewHumanActuator()
	return set
}
