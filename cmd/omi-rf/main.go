package main

import (
	"omi-test-station/phases/rf"
	"omi-test-station/station"
)

func main() {
	p := rf.Phase()
	station.Run(p.Config, p.AppHex, p.NetHex)
}
