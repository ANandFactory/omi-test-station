package main

import (
	"omi-test-station/phases/fct"
	sdk "anf-station-sdk/station"
	_ "omi-test-station/omi"
)

func main() {
	sdk.RunSingle(fct.New())
}
