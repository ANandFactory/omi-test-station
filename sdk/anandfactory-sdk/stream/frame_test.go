package stream

import (
	"testing"
)

func TestFrameRoundTrip(t *testing.T) {
	t.Parallel()

	orig := &Frame{
		ChunkSeq:    42,
		RootAt:      1700000001000,
		RelayAt:     1700000001005,
		MediaType:   MediaAudio,
		Codec:       CodecOpus,
		SampleRate:  16000,
		Channels:    1,
		DurationMs:  20,
		LiveOrdinal: 7,
		Flags:       0,
		Data:        []byte("hello opus frame data"),
	}

	wire := orig.Marshal()
	if wire[0] != frameVersion {
		t.Fatalf("version byte: got %d, want %d", wire[0], frameVersion)
	}
	if len(wire) != minHeaderSize+len(orig.Data) {
		t.Fatalf("size: got %d, want %d", len(wire), minHeaderSize+len(orig.Data))
	}

	parsed, err := ParseFrame(wire)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}

	if parsed.ChunkSeq != orig.ChunkSeq {
		t.Errorf("ChunkSeq: got %d, want %d", parsed.ChunkSeq, orig.ChunkSeq)
	}
	if parsed.RootAt != orig.RootAt {
		t.Errorf("RootAt: got %d, want %d", parsed.RootAt, orig.RootAt)
	}
	if parsed.RelayAt != orig.RelayAt {
		t.Errorf("RelayAt: got %d, want %d", parsed.RelayAt, orig.RelayAt)
	}
	if parsed.MediaType != orig.MediaType {
		t.Errorf("MediaType: got %d, want %d", parsed.MediaType, orig.MediaType)
	}
	if parsed.Codec != orig.Codec {
		t.Errorf("Codec: got %d, want %d", parsed.Codec, orig.Codec)
	}
	if parsed.SampleRate != orig.SampleRate {
		t.Errorf("SampleRate: got %d, want %d", parsed.SampleRate, orig.SampleRate)
	}
	if parsed.Channels != orig.Channels {
		t.Errorf("Channels: got %d, want %d", parsed.Channels, orig.Channels)
	}
	if parsed.DurationMs != orig.DurationMs {
		t.Errorf("DurationMs: got %d, want %d", parsed.DurationMs, orig.DurationMs)
	}
	if parsed.LiveOrdinal != orig.LiveOrdinal {
		t.Errorf("LiveOrdinal: got %d, want %d", parsed.LiveOrdinal, orig.LiveOrdinal)
	}
	if parsed.Flags != orig.Flags {
		t.Errorf("Flags: got %d, want %d", parsed.Flags, orig.Flags)
	}
	if string(parsed.Data) != string(orig.Data) {
		t.Errorf("Data: got %q, want %q", parsed.Data, orig.Data)
	}
}

func TestFrameVideoRoundTrip(t *testing.T) {
	t.Parallel()

	orig := &Frame{
		ChunkSeq:    100,
		RootAt:      1700000050000,
		RelayAt:     1700000050002,
		MediaType:   MediaVideo,
		Codec:       CodecH264,
		SampleRate:  320,
		Channels:    240,
		DurationMs:  33,
		LiveOrdinal: 1,
		Flags:       0,
		Data:        make([]byte, 4096),
	}

	wire := orig.Marshal()
	parsed, err := ParseFrame(wire)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if parsed.MediaType != MediaVideo {
		t.Errorf("MediaType: got %d, want %d", parsed.MediaType, MediaVideo)
	}
	if parsed.Codec != CodecH264 {
		t.Errorf("Codec: got %d, want %d", parsed.Codec, CodecH264)
	}
	if len(parsed.Data) != 4096 {
		t.Errorf("Data len: got %d, want 4096", len(parsed.Data))
	}
}

func TestFrameBackfillFlag(t *testing.T) {
	t.Parallel()

	orig := &Frame{
		ChunkSeq:  1,
		RootAt:    1000,
		RelayAt:   1000,
		MediaType: MediaAudio,
		Codec:     CodecPCM16,
		Flags:     FlagBackfill,
		Data:      []byte{0, 0},
	}

	wire := orig.Marshal()
	parsed, err := ParseFrame(wire)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if parsed.Flags&FlagBackfill == 0 {
		t.Error("backfill flag not preserved")
	}
}

func TestParseTooShort(t *testing.T) {
	t.Parallel()
	_, err := ParseFrame([]byte{2, 0, 0, 0, 0})
	if err == nil {
		t.Fatal("expected error for short frame")
	}
}

func TestParseBadVersion(t *testing.T) {
	t.Parallel()
	data := make([]byte, minHeaderSize)
	data[0] = 99
	_, err := ParseFrame(data)
	if err == nil {
		t.Fatal("expected error for bad version")
	}
}

func TestParseBadCRC(t *testing.T) {
	t.Parallel()

	f := &Frame{ChunkSeq: 1, RootAt: 1000, RelayAt: 1000, Data: []byte{1}}
	wire := f.Marshal()
	wire[len(wire)-1] ^= 0xFF // corrupt payload
	_, err := ParseFrame(wire)
	if err == nil {
		t.Fatal("expected CRC error")
	}
}

func TestFrameEmptyData(t *testing.T) {
	t.Parallel()

	orig := &Frame{
		ChunkSeq:  1,
		RootAt:    1000,
		RelayAt:   1000,
		MediaType: MediaAudio,
		Codec:     CodecOpus,
		Data:      nil,
	}

	wire := orig.Marshal()
	if len(wire) != minHeaderSize {
		t.Fatalf("expected header-only size %d, got %d", minHeaderSize, len(wire))
	}

	parsed, err := ParseFrame(wire)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(parsed.Data) != 0 {
		t.Errorf("expected empty data, got %d bytes", len(parsed.Data))
	}
}

func BenchmarkMarshal(b *testing.B) {
	f := &Frame{
		ChunkSeq:    1,
		RootAt:      1700000000000,
		RelayAt:     1700000000005,
		MediaType:   MediaAudio,
		Codec:       CodecOpus,
		SampleRate:  16000,
		Channels:    1,
		DurationMs:  20,
		LiveOrdinal: 1,
		Data:        make([]byte, 320),
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		f.Marshal()
	}
}

func BenchmarkParse(b *testing.B) {
	f := &Frame{
		ChunkSeq:  1,
		RootAt:    1700000000000,
		RelayAt:   1700000000005,
		MediaType: MediaAudio,
		Codec:     CodecOpus,
		Data:      make([]byte, 320),
	}
	wire := f.Marshal()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ParseFrame(wire)
	}
}
