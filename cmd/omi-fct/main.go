package main

import (
	"omi-test-station/phases/fct"
	"omi-test-station/station"
)

func main() {
	station.RunSingle(fct.New())
}
