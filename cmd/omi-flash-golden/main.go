package main

import (
	"omi-test-station/phases/flashgolden"
	"omi-test-station/station"
)

func main() {
	station.RunSingle(flashgolden.New())
}
