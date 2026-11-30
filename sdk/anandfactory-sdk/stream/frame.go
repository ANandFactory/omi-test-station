package stream

import (
	"encoding/binary"
	"hash/crc32"
)

const (
	frameVersion  = 2
	minHeaderSize = 41
)

// Media type constants.
const (
	MediaAudio uint8 = 0
	MediaVideo uint8 = 1
)

// Audio codec constants.
const (
	CodecOpus      uint8 = 0
	CodecOpusFS320 uint8 = 1
	CodecPCM16     uint8 = 2
	CodecPCM8      uint8 = 3
	CodecMulaw     uint8 = 4
	CodecAAC       uint8 = 5
	CodecLC3       uint8 = 6
)

// Video codec constants.
const (
	CodecH264  uint8 = 16
	CodecH265  uint8 = 17
	CodecMJPEG uint8 = 18
)

// Frame flags.
const (
	FlagBackfill uint8 = 0x01
)

// Frame is a single media frame ready to send over the wire.
type Frame struct {
	ChunkSeq    uint64
	RootAt      int64 // ms since epoch — when the data was captured on device
	RelayAt     int64 // ms since epoch — when the relay (phone/app) forwarded it
	MediaType   uint8
	Codec       uint8
	SampleRate  uint16
	Channels    uint8
	DurationMs  uint16
	LiveOrdinal uint32
	Flags       uint8
	Data        []byte
}

// Marshal encodes a Frame into the v2 binary wire format with CRC32.
func (f *Frame) Marshal() []byte {
	buf := make([]byte, minHeaderSize+len(f.Data))

	buf[0] = frameVersion
	// bytes [1:5] = CRC32, filled after encoding the rest

	binary.LittleEndian.PutUint64(buf[5:13], f.ChunkSeq)
	binary.LittleEndian.PutUint64(buf[13:21], uint64(f.RootAt))
	binary.LittleEndian.PutUint64(buf[21:29], uint64(f.RelayAt))
	buf[29] = f.MediaType
	buf[30] = f.Codec
	binary.LittleEndian.PutUint16(buf[31:33], f.SampleRate)
	buf[33] = f.Channels
	binary.LittleEndian.PutUint16(buf[34:36], f.DurationMs)
	binary.LittleEndian.PutUint32(buf[36:40], f.LiveOrdinal)
	buf[40] = f.Flags

	copy(buf[minHeaderSize:], f.Data)

	crc := crc32.ChecksumIEEE(buf[5:])
	binary.LittleEndian.PutUint32(buf[1:5], crc)

	return buf
}

// ParseFrame decodes a v2 binary frame from wire bytes.
// Returns an error if the frame is too short, wrong version, or CRC fails.
func ParseFrame(data []byte) (*Frame, error) {
	if len(data) < minHeaderSize {
		return nil, &FrameError{Reason: "too short", Got: len(data), Want: minHeaderSize}
	}
	if data[0] != frameVersion {
		return nil, &FrameError{Reason: "bad version", Got: int(data[0]), Want: frameVersion}
	}

	wireCRC := binary.LittleEndian.Uint32(data[1:5])
	computed := crc32.ChecksumIEEE(data[5:])
	if wireCRC != computed {
		return nil, &FrameError{Reason: "crc mismatch"}
	}

	return &Frame{
		ChunkSeq:    binary.LittleEndian.Uint64(data[5:13]),
		RootAt:      int64(binary.LittleEndian.Uint64(data[13:21])),
		RelayAt:     int64(binary.LittleEndian.Uint64(data[21:29])),
		MediaType:   data[29],
		Codec:       data[30],
		SampleRate:  binary.LittleEndian.Uint16(data[31:33]),
		Channels:    data[33],
		DurationMs:  binary.LittleEndian.Uint16(data[34:36]),
		LiveOrdinal: binary.LittleEndian.Uint32(data[36:40]),
		Flags:       data[40],
		Data:        data[minHeaderSize:],
	}, nil
}

// FrameError describes a frame parsing failure.
type FrameError struct {
	Reason string
	Got    int
	Want   int
}

func (e *FrameError) Error() string {
	if e.Got != 0 || e.Want != 0 {
		return "frame: " + e.Reason
	}
	return "frame: " + e.Reason
}
