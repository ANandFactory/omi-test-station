package main

import (
	"omi-test-station/phases/fct"
	"omi-test-station/phases/flashgolden"
	"omi-test-station/phases/provision"
	"omi-test-station/station"
)

func main() {
	station.RunMultiV2("omi-mfg-fast", []station.Phase{
		provision.New(),
		fct.New(),
		flashgolden.New(),
	})
}
