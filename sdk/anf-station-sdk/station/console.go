package station

import (
	"fmt"
	"os"
	"runtime"
)

func init() {
	enableConsole()
}

// FatalExit prints an error to stdout and exits. Use instead of fmt.Fprintf(os.Stderr) + os.Exit
// because Windows drops stderr on exit when output is redirected.
func FatalExit(format string, args ...interface{}) {
	msg := fmt.Sprintf(format, args...)
	fmt.Fprint(os.Stderr, msg)
	fmt.Fprint(os.Stdout, msg)
	flushAndExit(1)
}

// FatalExit2 prints an error to stdout and exits with code 2 (usage error).
func FatalExit2(format string, args ...interface{}) {
	msg := fmt.Sprintf(format, args...)
	fmt.Fprint(os.Stderr, msg)
	fmt.Fprint(os.Stdout, msg)
	flushAndExit(2)
}

func flushAndExit(code int) {
	os.Stdout.Close()
	os.Stderr.Close()
	os.Exit(code)
}

// colorsSupported returns true if the terminal supports ANSI escape codes.
func colorsSupported() bool {
	if os.Getenv("NO_COLOR") != "" {
		return false
	}
	if runtime.GOOS != "windows" {
		return true
	}
	return windowsVTEnabled
}
