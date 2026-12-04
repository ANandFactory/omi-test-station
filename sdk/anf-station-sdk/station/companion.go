package station

import (
	"bufio"
	"context"
	"embed"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

//go:embed embed/companion/anf-instrument.apk
var companionAPK []byte

func GetCompanionAPK() []byte { return companionAPK }

var (
	CompanionVersion string // set via ldflags, overridable via build.companion_version in config.yaml
)

const (
	CompanionPackage  = "com.anandfactory.omimfg"
	CompanionActivity = CompanionPackage + "/com.anandfactory.instrument.MainActivity"
	CompanionService  = CompanionPackage + "/com.anandfactory.instrument.InstrumentService"
	CompanionPort     = 8585
)

// EnsureCompanionApp makes sure the companion app is installed, running,
// and reachable on the Android phone. Returns nil when /health responds OK.
func EnsureCompanionApp(phoneSerial string) error {
	if len(companionAPK) == 0 {
		return fmt.Errorf("companion APK not embedded in this binary")
	}

	adb := adbCmd(phoneSerial)

	// 1. Check if app is installed and get version
	installedVersion := getInstalledVersion(adb)

	// 2. Install or upgrade if needed
	if installedVersion == "" {
		fmt.Println("  [companion] Not installed -- installing...")
		if err := installAPK(adb); err != nil {
			return fmt.Errorf("install companion APK: %w", err)
		}
		fmt.Println("  [companion] Installed companion app")
	} else if CompanionVersion != "" && installedVersion != CompanionVersion {
		fmt.Printf("  [companion] Upgrading %s -> %s...\n", installedVersion, CompanionVersion)
		if err := installAPK(adb); err != nil {
			return fmt.Errorf("upgrade companion APK: %w", err)
		}
		fmt.Printf("  [companion] Upgraded to %s\n", CompanionVersion)
	} else {
		fmt.Printf("  [companion] Already installed (v%s)\n", installedVersion)
	}

	// 3. Grant permissions (needed before first launch on Android 12+)
	for _, perm := range []string{
		"ACCESS_FINE_LOCATION", "BLUETOOTH_SCAN", "BLUETOOTH_CONNECT",
		"CAMERA", "POST_NOTIFICATIONS",
	} {
		adb("shell", "pm", "grant", CompanionPackage, "android.permission."+perm).CombinedOutput()
	}

	// 4. Start the app — use -S (force-stop first) and --include-stopped-packages
	// Android 16+ keeps sideloaded apps in "stopped" state until user-initiated launch.
	// First try the foreground service directly (bypasses stopped-activity restriction).
	out, err := adb("shell", "am", "startservice",
		"-n", CompanionService,
		"--ei", "port", fmt.Sprintf("%d", CompanionPort)).CombinedOutput()
	if err != nil || strings.Contains(string(out), "Error") {
		// Fallback: try activity launch (works on pre-Android 16)
		out, err = adb("shell", "am", "start", "-n", CompanionActivity).CombinedOutput()
		if err != nil {
			return fmt.Errorf("start companion app: %w\n%s", err, out)
		}
	}

	// 5. Set up ADB port forward
	out, err = adb("forward", fmt.Sprintf("tcp:%d", CompanionPort), fmt.Sprintf("tcp:%d", CompanionPort)).CombinedOutput()
	if err != nil {
		return fmt.Errorf("adb forward: %w\n%s", err, out)
	}

	// 6. Wait for /health to respond
	fmt.Print("  [companion] Waiting for HTTP server...")
	for i := 0; i < 15; i++ {
		time.Sleep(time.Second)
		resp, err := httpGet(fmt.Sprintf("http://localhost:%d/health", CompanionPort), 2)
		if err == nil {
			version, _ := resp["version"].(string)
			fmt.Printf(" ready (v%s)\n", version)
			return nil
		}
		fmt.Print(".")
	}
	fmt.Println(" timeout")
	return fmt.Errorf("companion app did not respond within 15 seconds")
}

// EnsureCompanionAlive checks the companion's /health endpoint and restarts if unresponsive.
func EnsureCompanionAlive(phoneSerial string) bool {
	_, err := httpGet(fmt.Sprintf("http://localhost:%d/health", CompanionPort), 3)
	if err == nil {
		return true
	}

	fmt.Println("  [companion] Not responding -- restarting...")
	adb := adbCmd(phoneSerial)
	adb("shell", "am", "force-stop", CompanionPackage).CombinedOutput()
	time.Sleep(time.Second)

	out, serr := adb("shell", "am", "startservice",
		"-n", CompanionService,
		"--ei", "port", fmt.Sprintf("%d", CompanionPort)).CombinedOutput()
	if serr != nil || strings.Contains(string(out), "Error") {
		adb("shell", "am", "start", "-n", CompanionActivity).CombinedOutput()
	}
	time.Sleep(3 * time.Second)

	adb("forward", fmt.Sprintf("tcp:%d", CompanionPort), fmt.Sprintf("tcp:%d", CompanionPort)).CombinedOutput()

	for i := 0; i < 5; i++ {
		_, err = httpGet(fmt.Sprintf("http://localhost:%d/health", CompanionPort), 3)
		if err == nil {
			fmt.Println("  [companion] Restarted OK")
			return true
		}
		time.Sleep(time.Second)
	}
	fmt.Println("  [companion] Failed to restart")
	return false
}

// StopCompanionApp force-stops the companion app and removes the ADB port forward.
func StopCompanionApp(phoneSerial string) {
	adb := adbCmd(phoneSerial)
	adb("shell", "am", "force-stop", CompanionPackage).CombinedOutput()
	adb("forward", "--remove", fmt.Sprintf("tcp:%d", CompanionPort)).CombinedOutput()
}

func adbCmd(serial string) func(args ...string) *exec.Cmd {
	return func(args ...string) *exec.Cmd {
		if serial != "" {
			return exec.Command("adb", append([]string{"-s", serial}, args...)...)
		}
		return exec.Command("adb", args...)
	}
}

func getInstalledVersion(adb func(...string) *exec.Cmd) string {
	out, err := adb("shell", "dumpsys", "package", CompanionPackage).CombinedOutput()
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "versionName=") {
			return strings.TrimPrefix(line, "versionName=")
		}
	}
	return ""
}

func installAPK(adb func(...string) *exec.Cmd) error {
	tmpFile, err := os.CreateTemp("", "anf-instrument-*.apk")
	if err != nil {
		return err
	}
	defer os.Remove(tmpFile.Name())

	if _, err := tmpFile.Write(companionAPK); err != nil {
		tmpFile.Close()
		return err
	}
	tmpFile.Close()

	// -r = replace existing, -g = grant all runtime permissions
	// Use context timeout — adb install hangs if Play Protect shows a dialog
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := adb("install", "-r", "-g", tmpFile.Name())
	cmd = exec.CommandContext(ctx, cmd.Path, cmd.Args[1:]...)
	out, err := cmd.CombinedOutput()
	if ctx.Err() == context.DeadlineExceeded {
		return fmt.Errorf("adb install timed out after 60s (Play Protect dialog? Run: adb shell settings put global verifier_verify_adb_installs 0)")
	}
	if err != nil {
		return fmt.Errorf("%w\n%s", err, out)
	}
	return nil
}

// CompanionAPKSize returns the size of the embedded APK.
func CompanionAPKSize() int {
	return len(companionAPK)
}

// StartCompanionLogCapture starts a background adb logcat stream filtered to the
// companion app's BLE instrument tags. Output is prefixed with [companion] and
// printed to Go's stdout so it gets captured by LogCapture and uploaded to the
// platform report. Call the returned stop function to end the capture.
func StartCompanionLogCapture(phoneSerial string) func() {
	adb := adbCmd(phoneSerial)

	adb("logcat", "-c").CombinedOutput()

	cmd := adb("logcat", "-v", "time", "-s",
		"ANFBleInstrument:*", "ANFBleManager:*", "ANFInstrumentService:*", "ANFHttpServer:*", "InstrumentRegistry:*")

	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return func() {}
	}
	cmd.Stderr = nil

	if err := cmd.Start(); err != nil {
		return func() {}
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		scanner := bufio.NewScanner(pipe)
		scanner.Buffer(make([]byte, 8192), 8192)
		for scanner.Scan() {
			fmt.Printf("  [companion] %s\n", scanner.Text())
		}
	}()

	return func() {
		cmd.Process.Kill()
		<-done
		cmd.Wait()
	}
}

// suppress unused embed import
var _ embed.FS
