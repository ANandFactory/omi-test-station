package main

import (
	"omi-test-station/phases/fct"
	"omi-test-station/station"
)

func main() {
	p := fct.Phase()
	station.Run(p.Config, p.AppHex, p.NetHex)
}
