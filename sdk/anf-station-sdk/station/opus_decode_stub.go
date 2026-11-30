//go:build !cgo

package station

import (
	"fmt"
	"runtime"
)

func opusError() error {
	hint := "install libopus-dev and rebuild with CGO_ENABLED=1"
	switch runtime.GOOS {
	case "darwin":
		hint = "brew install opus && CGO_ENABLED=1 make local-build PHASE=system"
	case "linux":
		hint = "apt install libopus-dev && CGO_ENABLED=1 make local-build PHASE=system"
	case "windows":
		hint = "install MSYS2, run: pacman -S mingw-w64-x86_64-opus mingw-w64-x86_64-gcc, then rebuild with CGO_ENABLED=1"
	}
	return fmt.Errorf("opus decoding requires cgo (%s)", hint)
}

func DecodeOpusFrames(frames [][]byte, outputPath string) (*DecodeResult, error) {
	return nil, opusError()
}

func DecodeOpusWalltime(frames [][]byte, timestamps []float64, outputPath string, captureStart, captureEnd float64) (*WalltimeDecodeResult, error) {
	return nil, opusError()
}

