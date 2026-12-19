package main

import (
	"omi-test-station/phases/provision"
	sdk "anf-station-sdk/station"
	_ "omi-test-station/omi"
)

func main() {
	sdk.RunSingle(provision.New())
}
