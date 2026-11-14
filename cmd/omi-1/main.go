package main

import (
	"omi-test-station/phases/fct"
	"omi-test-station/phases/flashgolden"
	"omi-test-station/phases/provision"
	"omi-test-station/phases/system"
	"omi-test-station/station"
)

func main() {
	station.RunMulti("omi-1", []station.PhaseDefinition{
		provision.Phase(),
		fct.Phase(),
		system.Phase(),
		flashgolden.Phase(),
	})
}
