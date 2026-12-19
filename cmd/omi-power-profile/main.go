package main

import (
	"omi-test-station/phases/powerprofile"
	sdk "anf-station-sdk/station"
	_ "omi-test-station/omi"
)

func main() {
	sdk.RunSingle(powerprofile.New())
}
