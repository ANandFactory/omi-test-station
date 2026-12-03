package station

import (
	"fmt"
	"strings"
)

const (
	colorReset  = "\033[0m"
	colorBold   = "\033[1m"
	colorRed    = "\033[91m"
	colorGreen  = "\033[92m"
	bgGreen     = "\033[42;97;1m"
	bgRed       = "\033[41;97;1m"
)

const bannerWidth = 60

func PrintVerdictBanner(label string, verdict string, passed, failed, skipped int, elapsed string) {
	bg := bgGreen
	if verdict != "PASS" {
		bg = bgRed
	}

	pad := func(s string) string {
		if len(s) < bannerWidth {
			return s + strings.Repeat(" ", bannerWidth-len(s))
		}
		return s
	}

	blank := strings.Repeat(" ", bannerWidth)
	title := pad(fmt.Sprintf("  %s — %s", label, verdict))
	stats := pad(fmt.Sprintf("  %dP / %dF / %dS    %s", passed, failed, skipped, elapsed))

	fmt.Printf("\n%s%s%s\n", bg, blank, colorReset)
	fmt.Printf("%s%s%s\n", bg, title, colorReset)
	fmt.Printf("%s%s%s\n", bg, stats, colorReset)
	fmt.Printf("%s%s%s\n\n", bg, blank, colorReset)
}

func PrintNextSteps(verdict string, runDir string, reportPath string, serial string) {
	if verdict == "PASS" {
		fmt.Printf("%s%s  ✓  UNIT PASSED — ready for next station%s\n", colorGreen, colorBold, colorReset)
	} else {
		fmt.Printf("%s%s  ✗  UNIT FAILED — set aside for review%s\n", colorRed, colorBold, colorReset)
	}

	if serial != "" {
		fmt.Printf("     Serial:  %s\n", serial)
	}
	if reportPath != "" {
		fmt.Printf("     Report:  %s\n", reportPath)
	} else if runDir != "" {
		fmt.Printf("     Run dir: %s\n", runDir)
	}
	fmt.Println()
}
