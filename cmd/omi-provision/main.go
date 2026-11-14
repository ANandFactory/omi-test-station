package main

import (
	"omi-test-station/phases/provision"
	"omi-test-station/station"
)

func main() {
	station.RunSingle(provision.New())
}
