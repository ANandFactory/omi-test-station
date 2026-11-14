package main

import (
	"omi-test-station/phases/system"
	"omi-test-station/station"
)

func main() {
	station.RunSingle(system.New())
}
