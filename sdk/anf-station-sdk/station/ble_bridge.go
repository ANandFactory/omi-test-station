package station

import (
	"context"
	_ "embed"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

//go:embed embed/ble_bridge.py
var embeddedBLEBridge []byte

const bleakBridgePort = 8586

// BleakBridgeBLEHost provides BLE operations on macOS via a thin Python WebSocket bridge.
type BleakBridgeBLEHost struct {
	port   int
	proc   *exec.Cmd
	open   bool
	client *bleWSClient
}

func NewBleakBridgeBLEHost() *BleakBridgeBLEHost {
	return &BleakBridgeBLEHost{port: bleakBridgePort}
}

func (b *BleakBridgeBLEHost) Name() string { return "bleak-bridge" }

func (b *BleakBridgeBLEHost) Open(ctx context.Context) error {
	if b.open {
		return nil
	}

	// Kill orphaned bridge from a previous crashed run using our PID file.
	cleanupBridgePID()

	scriptPath := b.findBridgeScript()
	if scriptPath == "" {
		return fmt.Errorf("ble_bridge.py not found -- embedded script could not be extracted")
	}

	pythonBin := FindPython()
	b.proc = exec.Command(pythonBin, "-I", scriptPath, "--port", fmt.Sprintf("%d", b.port))
	b.proc.Stderr = os.Stderr
	if err := b.proc.Start(); err != nil {
		return fmt.Errorf("start BLE bridge: %w", err)
	}

	// We own this PID — write it so we can clean up after a crash.
	writeBridgePID(b.proc.Process.Pid)

	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if b.tryConnect() {
			b.open = true
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}

	b.proc.Process.Kill()
	b.proc = nil
	removeBridgePID()
	return fmt.Errorf("BLE bridge did not become ready within 10s")
}

func (b *BleakBridgeBLEHost) tryConnect() bool {
	c := newBLEWSClient(b.port)
	if err := c.Connect(); err != nil {
		return false
	}
	b.client = c
	return true
}

func (b *BleakBridgeBLEHost) Close() error {
	if b.client != nil {
		b.client.Close()
		b.client = nil
	}
	if b.proc != nil && b.proc.Process != nil {
		b.proc.Process.Kill()
		b.proc.Wait()
		b.proc = nil
	}
	removeBridgePID()
	b.open = false
	return nil
}

func bridgePIDPath() string {
	return filepath.Join(os.TempDir(), "omi-ble-bridge.pid")
}

func writeBridgePID(pid int) {
	os.WriteFile(bridgePIDPath(), []byte(fmt.Sprintf("%d", pid)), 0644)
}

func removeBridgePID() {
	os.Remove(bridgePIDPath())
}

func cleanupBridgePID() {
	data, err := os.ReadFile(bridgePIDPath())
	if err != nil {
		return
	}
	pid := strings.TrimSpace(string(data))
	if pid == "" {
		removeBridgePID()
		return
	}

	switch runtime.GOOS {
	case "windows":
		out, _ := exec.Command("tasklist", "/FI", "PID eq "+pid, "/NH").Output()
		if strings.Contains(string(out), pid) {
			exec.Command("taskkill", "/F", "/PID", pid).Run()
			fmt.Printf("  [ble-bridge] Killed orphaned bridge (PID %s)\n", pid)
			time.Sleep(time.Second)
		}
	default:
		if err := exec.Command("kill", "-0", pid).Run(); err == nil {
			exec.Command("kill", "-9", pid).Run()
			fmt.Printf("  [ble-bridge] Killed orphaned bridge (PID %s)\n", pid)
			time.Sleep(time.Second)
		}
	}
	removeBridgePID()
}

func (b *BleakBridgeBLEHost) IsOpen() bool { return b.open }

func (b *BleakBridgeBLEHost) findBridgeScript() string {
	if len(embeddedBLEBridge) > 0 {
		tmp := filepath.Join(os.TempDir(), "omi-ble-bridge.py")
		if err := os.WriteFile(tmp, embeddedBLEBridge, 0755); err == nil {
			return tmp
		}
	}
	return ""
}

func FindPython() string {
	if runtime.GOOS == "windows" {
		if p, err := exec.LookPath("python"); err == nil {
			return p
		}
	}
	if p, err := exec.LookPath("python3"); err == nil {
		return p
	}
	if p, err := exec.LookPath("python"); err == nil {
		return p
	}
	return "python3"
}

func (b *BleakBridgeBLEHost) Scan(ctx context.Context, timeout int) ([]BLEDevice, error) {
	if b.client == nil {
		return nil, fmt.Errorf("BLE bridge not open")
	}
	return b.client.Scan(ctx, timeout)
}

func (b *BleakBridgeBLEHost) Connect(ctx context.Context, addr string) (BLEConnection, error) {
	if b.client == nil {
		return nil, fmt.Errorf("BLE bridge not open")
	}
	return b.client.BLEConnect(ctx, addr)
}
