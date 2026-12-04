package main

import (
	"omi-test-station/phases/mfg"
	"omi-test-station/station"
)

func main() {
	station.RunSingle(mfg.New())
}
