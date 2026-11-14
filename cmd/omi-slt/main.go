package main

import (
	"omi-test-station/phases/slt"
	"omi-test-station/station"
)

func main() {
	station.RunSingle(slt.New())
}
