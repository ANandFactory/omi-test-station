package main

import (
	"omi-test-station/phases/fct"
	"omi-test-station/phases/flashgolden"
	"omi-test-station/phases/provision"
	"omi-test-station/phases/system"
	"omi-test-station/station"
)

func main() {
	station.RunMultiV2("omi-1", []station.Phase{
		provision.New(),
		fct.New(),
		system.New(),
		flashgolden.New(),
	})
}
