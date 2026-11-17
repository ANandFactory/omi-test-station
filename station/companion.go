package station

import (
	"embed"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

//go:embed embed/companion/omi-companion.apk
var companionAPK []byte

var (
	CompanionVersion string // set via ldflags, overridable via build.companion_version in config.yaml
	CompanionAPKHash string // set via ldflags, overridable via build.companion_apk_hash in config.yaml
)

const (
	companionPackage  = "com.anandfactory.omi"
	companionActivity = companionPackage + "/.MainActivity"
	companionPort     = 8585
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
		fmt.Println("  [companion] Not installed — installing...")
		if err := installAPK(adb); err != nil {
			return fmt.Errorf("install companion APK: %w", err)
		}
		fmt.Println("  [companion] Installed companion app")
	} else if CompanionVersion != "" && installedVersion != CompanionVersion {
		fmt.Printf("  [companion] Upgrading %s → %s...\n", installedVersion, CompanionVersion)
		if err := installAPK(adb); err != nil {
			return fmt.Errorf("upgrade companion APK: %w", err)
		}
		fmt.Printf("  [companion] Upgraded to %s\n", CompanionVersion)
	} else if CompanionAPKHash != "" && !apkHashMatches(adb) {
		fmt.Printf("  [companion] APK hash changed — reinstalling v%s...\n", installedVersion)
		if err := installAPK(adb); err != nil {
			return fmt.Errorf("reinstall companion APK: %w", err)
		}
		fmt.Printf("  [companion] Reinstalled v%s\n", CompanionVersion)
	} else {
		fmt.Printf("  [companion] Already installed (v%s)\n", installedVersion)
	}

	// 3. Grant permissions (needed before first launch on Android 12+)
	for _, perm := range []string{
		"ACCESS_FINE_LOCATION", "BLUETOOTH_SCAN", "BLUETOOTH_CONNECT",
		"CAMERA", "POST_NOTIFICATIONS",
	} {
		adb("shell", "pm", "grant", companionPackage, "android.permission."+perm).CombinedOutput()
	}

	// 4. Start the app — use -S (force-stop first) and --include-stopped-packages
	// Android 16+ keeps sideloaded apps in "stopped" state until user-initiated launch.
	// First try the foreground service directly (bypasses stopped-activity restriction).
	out, err := adb("shell", "am", "startservice",
		"-n", companionPackage+"/.CompanionService",
		"--ei", "port", fmt.Sprintf("%d", companionPort)).CombinedOutput()
	if err != nil || strings.Contains(string(out), "Error") {
		// Fallback: try activity launch (works on pre-Android 16)
		out, err = adb("shell", "am", "start", "-n", companionActivity).CombinedOutput()
		if err != nil {
			return fmt.Errorf("start companion app: %w\n%s", err, out)
		}
	}

	// 5. Set up ADB port forward
	out, err = adb("forward", fmt.Sprintf("tcp:%d", companionPort), fmt.Sprintf("tcp:%d", companionPort)).CombinedOutput()
	if err != nil {
		return fmt.Errorf("adb forward: %w\n%s", err, out)
	}

	// 6. Wait for /health to respond
	fmt.Print("  [companion] Waiting for HTTP server...")
	for i := 0; i < 15; i++ {
		time.Sleep(time.Second)
		resp, err := httpGet(fmt.Sprintf("http://localhost:%d/health", companionPort), 2)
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
	_, err := httpGet(fmt.Sprintf("http://localhost:%d/health", companionPort), 3)
	if err == nil {
		return true
	}

	fmt.Println("  [companion] Not responding — restarting...")
	adb := adbCmd(phoneSerial)
	adb("shell", "am", "force-stop", companionPackage).CombinedOutput()
	time.Sleep(time.Second)

	out, serr := adb("shell", "am", "startservice",
		"-n", companionPackage+"/.CompanionService",
		"--ei", "port", fmt.Sprintf("%d", companionPort)).CombinedOutput()
	if serr != nil || strings.Contains(string(out), "Error") {
		adb("shell", "am", "start", "-n", companionActivity).CombinedOutput()
	}
	time.Sleep(3 * time.Second)

	adb("forward", fmt.Sprintf("tcp:%d", companionPort), fmt.Sprintf("tcp:%d", companionPort)).CombinedOutput()

	for i := 0; i < 5; i++ {
		_, err = httpGet(fmt.Sprintf("http://localhost:%d/health", companionPort), 3)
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
	adb("shell", "am", "force-stop", companionPackage).CombinedOutput()
	adb("forward", "--remove", fmt.Sprintf("tcp:%d", companionPort)).CombinedOutput()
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
	out, err := adb("shell", "dumpsys", "package", companionPackage).CombinedOutput()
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
	tmpFile, err := os.CreateTemp("", "omi-companion-*.apk")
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
	out, err := adb("install", "-r", "-g", tmpFile.Name()).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%w\n%s", err, out)
	}
	return nil
}

func apkHashMatches(adb func(...string) *exec.Cmd) bool {
	// Use pm path to get the actual installed APK path (avoids glob issues with ~~random== dirs)
	pathOut, err := adb("shell", "pm", "path", companionPackage).CombinedOutput()
	if err != nil {
		return false
	}
	apkPath := strings.TrimPrefix(strings.TrimSpace(string(pathOut)), "package:")
	if apkPath == "" {
		return false
	}
	out, err := adb("shell", "sha256sum", apkPath).CombinedOutput()
	if err != nil {
		return false
	}
	fields := strings.Fields(string(out))
	if len(fields) == 0 {
		return false
	}
	return fields[0] == CompanionAPKHash
}

// CompanionAPKSize returns the size of the embedded APK.
func CompanionAPKSize() int {
	return len(companionAPK)
}

// suppress unused embed import
var _ embed.FS
