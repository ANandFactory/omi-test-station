package main

import (
	_ "embed"

	"omi-test-station/station"
)

//go:embed embed/merged.hex
var appHex []byte

//go:embed embed/merged_CPUNET.hex
var netHex []byte

func main() {
	station.Run(station.PhaseConfig{
		ID:         "acoustic",
		Name:       "Acoustic",
		FullName:   "Acoustic Quality Validation",
		Stage:      "acoustic",
		Commands:   []string{"acoustic noisefloor", "acoustic rms", "acoustic tone 1000"},
		StartMark:  "",
		EndPrefix:  "",
		MetaPrefix: "",
		Purpose:     "Acoustic — Microphone Quality Validation",
		BinaryName:  "omi-acoustic",
		StationOnly: true,
	}, appHex, netHex)
}
