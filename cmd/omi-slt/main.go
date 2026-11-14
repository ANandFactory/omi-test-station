package main

import (
	"omi-test-station/phases/slt"
	"omi-test-station/station"
)

func main() {
	p := slt.Phase()
	station.Run(p.Config, p.AppHex, p.NetHex)
}
