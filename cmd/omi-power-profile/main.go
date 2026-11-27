package main

import (
	"omi-test-station/phases/powerprofile"
	"omi-test-station/station"
)

func main() {
	station.RunSingle(powerprofile.New())
}
