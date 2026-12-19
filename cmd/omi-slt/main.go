package main

import (
	"omi-test-station/phases/slt"
	sdk "anf-station-sdk/station"
	_ "omi-test-station/omi"
)

func main() {
	sdk.RunSingle(slt.New())
}
