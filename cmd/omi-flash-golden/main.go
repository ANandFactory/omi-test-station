package main

import (
	"omi-test-station/phases/flashgolden"
	"omi-test-station/station"
)

func main() {
	p := flashgolden.Phase()
	station.Run(p.Config, p.AppHex, p.NetHex)
}
