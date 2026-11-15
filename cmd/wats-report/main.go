package main

import (
	"fmt"
	"os"

	"omi-test-station/station"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintf(os.Stderr, "Usage: wats-report <run-dir>\n")
		os.Exit(1)
	}
	station.GenerateWATSReport(os.Args[1])
}
