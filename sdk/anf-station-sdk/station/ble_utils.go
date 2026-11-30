package station

import (
	"fmt"
	"os/exec"
	"time"
)

func toggleBluetooth() {
	if _, err := exec.LookPath("blueutil"); err == nil {
		fmt.Println("Toggling macOS Bluetooth...")
		exec.Command("blueutil", "--power", "0").Run()
		time.Sleep(1 * time.Second)
		exec.Command("blueutil", "--power", "1").Run()
		time.Sleep(1 * time.Second)
	}
}
