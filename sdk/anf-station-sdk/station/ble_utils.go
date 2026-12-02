package station

import (
	"fmt"
	"os/exec"
	"runtime"
	"time"
)

func ToggleBluetooth() {
	switch runtime.GOOS {
	case "darwin":
		if _, err := exec.LookPath("blueutil"); err == nil {
			fmt.Println("Toggling macOS Bluetooth...")
			exec.Command("blueutil", "--power", "0").Run()
			time.Sleep(1 * time.Second)
			exec.Command("blueutil", "--power", "1").Run()
			time.Sleep(1 * time.Second)
		}
	case "windows":
		fmt.Println("Toggling Windows Bluetooth...")
		exec.Command("powershell", "-c",
			"Get-PnpDevice -Class Bluetooth | Where-Object Status -eq OK | Disable-PnpDevice -Confirm:$false; "+
				"Start-Sleep -Seconds 1; "+
				"Get-PnpDevice -Class Bluetooth | Enable-PnpDevice -Confirm:$false").Run()
		time.Sleep(1 * time.Second)
	case "linux":
		if _, err := exec.LookPath("bluetoothctl"); err == nil {
			fmt.Println("Toggling Linux Bluetooth...")
			exec.Command("bluetoothctl", "power", "off").Run()
			time.Sleep(1 * time.Second)
			exec.Command("bluetoothctl", "power", "on").Run()
			time.Sleep(1 * time.Second)
		}
	}
}

func EnsureBluetoothOn() {
	switch runtime.GOOS {
	case "darwin":
		if p, err := exec.LookPath("blueutil"); err == nil {
			exec.Command(p, "--power", "1").Run()
		}
	case "windows":
		exec.Command("powershell", "-c",
			"Get-PnpDevice -Class Bluetooth | Enable-PnpDevice -Confirm:$false").Run()
	case "linux":
		if _, err := exec.LookPath("bluetoothctl"); err == nil {
			exec.Command("bluetoothctl", "power", "on").Run()
		}
	}
}
