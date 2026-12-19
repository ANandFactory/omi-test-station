package main

import (
	"omi-test-station/phases/rf"
	sdk "anf-station-sdk/station"
	_ "omi-test-station/omi"
)

func main() {
	sdk.RunSingle(rf.New())
}
