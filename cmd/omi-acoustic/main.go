package main

import (
	"omi-test-station/phases/acoustic"
	sdk "anf-station-sdk/station"
	_ "omi-test-station/omi"
)

func main() {
	sdk.RunSingle(acoustic.New())
}
