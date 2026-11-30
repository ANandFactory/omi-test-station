package station

import (
	_ "embed"
	"os"
	"path/filepath"
	"sync"
)

//go:embed embed/audio/conv_speech_10s.wav
var embeddedSpeechWAV []byte

//go:embed embed/audio/aad_wake_tone.wav
var embeddedAADWakeTone []byte

var audioExtractOnce sync.Once
var audioExtractDir string

// extractEmbeddedAudio writes embedded audio files to a temp directory once,
// returns the directory path.
func extractEmbeddedAudio() string {
	audioExtractOnce.Do(func() {
		dir, err := os.MkdirTemp("", "omi-audio-embed-*")
		if err != nil {
			return
		}
		os.MkdirAll(filepath.Join(dir, "audio"), 0755)
		os.WriteFile(filepath.Join(dir, "audio", "conv_speech_10s.wav"), embeddedSpeechWAV, 0644)
		os.WriteFile(filepath.Join(dir, "audio", "aad_wake_tone.wav"), embeddedAADWakeTone, 0644)
		audioExtractDir = dir
	})
	return audioExtractDir
}

func GetEmbeddedSpeechWAV() []byte    { return embeddedSpeechWAV }
func GetEmbeddedAADWakeTone() []byte   { return embeddedAADWakeTone }

// EmbeddedAudioPath returns the path to an extracted embedded audio file,
// or "" if the file isn't embedded.
func EmbeddedAudioPath(name string) string {
	dir := extractEmbeddedAudio()
	if dir == "" {
		return ""
	}
	p := filepath.Join(dir, "audio", name)
	if _, err := os.Stat(p); err == nil {
		return p
	}
	return ""
}
