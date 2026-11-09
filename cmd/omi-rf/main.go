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
		ID:         "rf",
		Name:       "RF",
		FullName:   "RF Radio Validation",
		Stage:      "rf",
		Commands:   []string{"rf_test"},
		StartMark:  "RF_TEST_START",
		EndPrefix:  "RF_TEST_END",
		MetaPrefix: "",
		Purpose:     "RF — BLE Radio Validation",
		BinaryName:  "omi-rf",
		StationOnly: true,
	}, appHex, netHex)
}
