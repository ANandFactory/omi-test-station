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
		ID:         "slt",
		Name:       "SLT",
		FullName:   "System Level Test",
		Stage:      "slt",
		Commands:   []string{"slt mic_to_sd 5", "slt mic_to_ble 5", "slt sd_to_ble"},
		StartMark:  "SLT_START",
		EndPrefix:  "SLT_END",
		MetaPrefix: "SLT_META",
		Purpose:     "SLT — Audio Path End-to-End (mic→SD, mic→BLE, SD→BLE)",
		BinaryName:  "omi-slt",
		StationOnly: true,
	}, appHex, netHex)
}
