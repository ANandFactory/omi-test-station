package main

import (
	"omi-test-station/phases/flashgolden"
	sdk "anf-station-sdk/station"
	_ "omi-test-station/omi"
)

func main() {
	sdk.RunSingle(flashgolden.New())
}
