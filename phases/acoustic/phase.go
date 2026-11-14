package acoustic

import (
	_ "embed"

	"omi-test-station/station"
)

//go:embed embed/merged.hex
var appHex []byte

//go:embed embed/merged_CPUNET.hex
var netHex []byte

//go:embed embed/tone_1khz_5s.wav
var toneWAV []byte

func Phase() station.PhaseDefinition {
	return station.PhaseDefinition{
		Config: station.PhaseConfig{
			ID:         "acoustic",
			Name:       "Acoustic",
			FullName:   "Acoustic Quality Validation",
			Stage:      "acoustic",
			Commands:   []string{"acoustic noisefloor", "acoustic rms", "acoustic tone 1000"},
			Purpose:    "Acoustic — Microphone Quality Validation",
			BinaryName: "omi-acoustic",
			AudioMap: map[string]station.AudioPlayback{
				"acoustic tone": {WAV: toneWAV, Name: "tone_1khz_5s.wav"},
			},
		},
		AppHex: appHex,
		NetHex: netHex,
	}
}
