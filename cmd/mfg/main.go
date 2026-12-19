package main

import (
	"omi-test-station/phases/mfg"
	sdk "anf-station-sdk/station"
	_ "omi-test-station/omi"
)

func main() {
	sdk.RunSingle(mfg.New())
}
