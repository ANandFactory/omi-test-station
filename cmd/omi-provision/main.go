package main

import (
	"omi-test-station/phases/provision"
	"omi-test-station/station"
)

func main() {
	p := provision.Phase()
	station.Run(p.Config, p.AppHex, p.NetHex)
}
