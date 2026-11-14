package main

import (
	"omi-test-station/phases/system"
	"omi-test-station/station"
)

func main() {
	p := system.Phase()
	station.Run(p.Config, p.AppHex, p.NetHex)
}
