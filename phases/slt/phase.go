package slt

import (
	_ "embed"

	"omi-test-station/station"
)

//go:embed embed/merged.hex
var appHex []byte

//go:embed embed/merged_CPUNET.hex
var netHex []byte

//go:embed embed/conv_speech_5s.wav
var speechWAV []byte

func Phase() station.PhaseDefinition {
	return station.PhaseDefinition{
		Config: station.PhaseConfig{
			ID:         "slt",
			Name:       "SLT",
			FullName:   "System Level Test",
			Stage:      "slt",
			Commands:   []string{"slt mic_to_sd 5", "slt mic_to_ble 5", "slt sd_to_ble"},
			Purpose:    "SLT — Audio Path End-to-End (mic→SD, mic→BLE, SD→BLE)",
			BinaryName: "omi-slt",
			AudioMap: map[string]station.AudioPlayback{
				"slt mic_to_sd":  {WAV: speechWAV, Name: "conv_speech_5s.wav"},
				"slt mic_to_ble": {WAV: speechWAV, Name: "conv_speech_5s.wav"},
			},
		},
		AppHex: appHex,
		NetHex: netHex,
	}
}
