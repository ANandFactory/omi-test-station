package station

import (
	"fmt"
	"strings"
)

const (
	colorReset = "\033[0m"
	colorBold  = "\033[1m"
	colorRed   = "\033[91m"
	colorGreen = "\033[92m"
	bgGreen    = "\033[42;97;1m"
	bgRed      = "\033[41;97;1m"
)

const bannerWidth = 60

var asciiPASS = []string{
	` ██████   █████  ███████ ███████ `,
	` ██   ██ ██   ██ ██      ██      `,
	` ██████  ███████ ███████ ███████ `,
	` ██      ██   ██      ██      ██ `,
	` ██      ██   ██ ███████ ███████ `,
}

var asciiFAIL = []string{
	` ███████  █████  ██ ██      `,
	` ██      ██   ██ ██ ██      `,
	` █████   ███████ ██ ██      `,
	` ██      ██   ██ ██ ██      `,
	` ██      ██   ██ ██ ███████ `,
}

func PrintVerdictBanner(label string, verdict string, passed, failed, skipped int, elapsed string) {
	bg := bgGreen
	art := asciiPASS
	if verdict != "PASS" {
		bg = bgRed
		art = asciiFAIL
	}

	pad := func(s string) string {
		// Count visible width (runes, not bytes) for correct padding with unicode block chars
		w := 0
		for _, r := range s {
			w++
			_ = r
		}
		if w < bannerWidth {
			return s + strings.Repeat(" ", bannerWidth-w)
		}
		return s
	}

	blank := strings.Repeat(" ", bannerWidth)
	info := pad(fmt.Sprintf("  %s  %dP / %dF / %dS  %s", label, passed, failed, skipped, elapsed))

	fmt.Printf("\n%s%s%s\n", bg, blank, colorReset)
	for _, line := range art {
		fmt.Printf("%s%s%s\n", bg, pad(line), colorReset)
	}
	fmt.Printf("%s%s%s\n", bg, blank, colorReset)
	fmt.Printf("%s%s%s\n", bg, info, colorReset)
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
