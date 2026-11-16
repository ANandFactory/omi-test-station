package station

import (
	"encoding/binary"
	"os"
)

const (
	OpusSampleRate    = 16000
	OpusChannels      = 1
	OpusFrameSamples  = 320 // 20ms at 16kHz
	OpusFrameDuration = 0.02 // seconds
)

type DecodeResult struct {
	Decoded    int     `json:"decoded"`
	Errors     int     `json:"errors"`
	DurationS  float64 `json:"duration_s"`
	File       string  `json:"file,omitempty"`
	SizeBytes  int64   `json:"size_bytes,omitempty"`
}

type WalltimeDecodeResult struct {
	Decoded    int         `json:"decoded"`
	Errors     int         `json:"errors"`
	DurationS  float64     `json:"duration_s"`
	AudioS     float64     `json:"audio_s"`
	SilenceS   float64     `json:"silence_s"`
	AudioPct   float64     `json:"audio_pct"`
	Gaps       int         `json:"gaps"`
	GapDetails []GapDetail `json:"gap_details,omitempty"`
	File       string      `json:"file,omitempty"`
	SizeBytes  int64       `json:"size_bytes,omitempty"`
}

type GapDetail struct {
	StartS    float64 `json:"start_s"`
	EndS      float64 `json:"end_s"`
	DurationS float64 `json:"duration_s"`
}

// ParseRingBufferFrames parses raw ring buffer data into Opus frames.
// Ring packets are 444 bytes: [4B timestamp][440B packed Opus].
// Packed format: [1B frame_len][opus_data...] repeated.
func ParseRingBufferFrames(data []byte) [][]byte {
	const packetSize = 444
	const headerSize = 4
	var frames [][]byte

	for offset := 0; offset+packetSize <= len(data); offset += packetSize {
		packed := data[offset+headerSize : offset+packetSize]
		pos := 0
		for pos < len(packed) {
			frameLen := int(packed[pos])
			pos++
			if frameLen == 0 {
				continue
			}
			if pos+frameLen >= len(packed) {
				break
			}
			frame := make([]byte, frameLen)
			copy(frame, packed[pos:pos+frameLen])
			frames = append(frames, frame)
			pos += frameLen
		}
	}
	return frames
}

func writeWAV(path string, samples []int16, sampleRate, channels int) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()

	dataSize := len(samples) * 2
	bitsPerSample := 16
	blockAlign := channels * bitsPerSample / 8
	byteRate := sampleRate * blockAlign

	// RIFF header
	f.Write([]byte("RIFF"))
	binary.Write(f, binary.LittleEndian, uint32(36+dataSize))
	f.Write([]byte("WAVE"))

	// fmt chunk
	f.Write([]byte("fmt "))
	binary.Write(f, binary.LittleEndian, uint32(16))
	binary.Write(f, binary.LittleEndian, uint16(1)) // PCM
	binary.Write(f, binary.LittleEndian, uint16(channels))
	binary.Write(f, binary.LittleEndian, uint32(sampleRate))
	binary.Write(f, binary.LittleEndian, uint32(byteRate))
	binary.Write(f, binary.LittleEndian, uint16(blockAlign))
	binary.Write(f, binary.LittleEndian, uint16(bitsPerSample))

	// data chunk
	f.Write([]byte("data"))
	binary.Write(f, binary.LittleEndian, uint32(dataSize))
	return binary.Write(f, binary.LittleEndian, samples)
}

func round1(v float64) float64 {
	return float64(int(v*10+0.5)) / 10
}

func round2(v float64) float64 {
	return float64(int(v*100+0.5)) / 100
}
