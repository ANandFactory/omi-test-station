package main

import (
	"omi-test-station/phases/acoustic"
	"omi-test-station/station"
)

func main() {
	station.RunSingle(acoustic.New())
}
