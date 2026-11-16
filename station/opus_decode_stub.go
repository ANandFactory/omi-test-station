//go:build !cgo

package station

import "fmt"

func DecodeOpusFrames(frames [][]byte, outputPath string) (*DecodeResult, error) {
	return nil, fmt.Errorf("opus decoding requires cgo (install libopus and rebuild with CGO_ENABLED=1)")
}

func DecodeOpusWalltime(frames [][]byte, timestamps []float64, outputPath string, captureStart, captureEnd float64) (*WalltimeDecodeResult, error) {
	return nil, fmt.Errorf("opus decoding requires cgo (install libopus and rebuild with CGO_ENABLED=1)")
}

