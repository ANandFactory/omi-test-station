package main

import (
	"omi-test-station/phases/acoustic"
	"omi-test-station/station"
)

func main() {
	p := acoustic.Phase()
	station.Run(p.Config, p.AppHex, p.NetHex)
}
