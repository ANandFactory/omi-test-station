package main

import (
	"omi-test-station/phases/fct"
	"omi-test-station/phases/flashgolden"
	"omi-test-station/phases/provisionlocal"
	"omi-test-station/phases/system"
	"omi-test-station/station"
)

func main() {
	station.RunMultiV2("omi-mfg-local", []station.Phase{
		provisionlocal.New(),
		fct.New(),
		system.New(),
		flashgolden.New(),
	})
}
