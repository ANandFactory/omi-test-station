package fct

import (
	_ "embed"

	"omi-test-station/station"
)

//go:embed embed/merged.hex
var appHex []byte

//go:embed embed/merged_CPUNET.hex
var netHex []byte

func Phase() station.PhaseDefinition {
	return station.PhaseDefinition{
		Config: station.PhaseConfig{
			ID:         "fct",
			Name:       "FCT",
			FullName:   "Functional Component Test",
			Stage:      "fct",
			Commands:   []string{"autotest"},
			StartMark:  "FCT_START",
			EndPrefix:  "FCT_END",
			MetaPrefix: "FCT_META",
			Purpose:    "FCT — Functional Component Tests",
			BinaryName: "omi-fct",
		},
		AppHex: appHex,
		NetHex: netHex,
	}
}
