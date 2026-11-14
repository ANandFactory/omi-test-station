package main

import (
	"omi-test-station/phases/rf"
	"omi-test-station/station"
)

func main() {
	station.RunSingle(rf.New())
}
