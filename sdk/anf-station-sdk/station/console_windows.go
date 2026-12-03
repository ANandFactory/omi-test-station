package station

import (
	"os"
	"syscall"
	"unsafe"
)

var windowsVTEnabled bool

const enableVirtualTerminalProcessing = 0x0004

func enableConsole() {
	kernel32 := syscall.NewLazyDLL("kernel32.dll")

	// Enable UTF-8 output
	setConsoleOutputCP := kernel32.NewProc("SetConsoleOutputCP")
	setConsoleOutputCP.Call(uintptr(65001))

	// Enable ANSI/VT escape codes
	getConsoleMode := kernel32.NewProc("GetConsoleMode")
	setConsoleMode := kernel32.NewProc("SetConsoleMode")

	handle := os.Stdout.Fd()
	var mode uint32
	r, _, _ := getConsoleMode.Call(handle, uintptr(unsafe.Pointer(&mode)))
	if r != 0 {
		r, _, _ = setConsoleMode.Call(handle, uintptr(mode|enableVirtualTerminalProcessing))
		windowsVTEnabled = r != 0
	}
}
