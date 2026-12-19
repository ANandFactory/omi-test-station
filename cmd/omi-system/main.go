package main

import (
	"omi-test-station/phases/system"
	sdk "anf-station-sdk/station"
	_ "omi-test-station/omi"
)

func main() {
	sdk.RunSingle(system.New())
}
