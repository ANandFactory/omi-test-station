package station

import (
	"fmt"
	"strings"
)

const (
	ansiReset = "\033[0m"
	ansiBold  = "\033[1m"
	ansiRed   = "\033[91m"
	ansiGreen = "\033[92m"
	ansiBgOK  = "\033[42;97;1m"
	ansiBgNG  = "\033[41;97;1m"
)

func color(code string) string {
	if !colorsSupported() {
		return ""
	}
	return code
}

const bannerWidth = 60

var asciiPASS = []string{
	` ######   #####  ####### ####### `,
	` ##   ## ##   ## ##      ##      `,
	` ######  ####### ####### ####### `,
	` ##      ##   ##      ##      ## `,
	` ##      ##   ## ####### ####### `,
}

var asciiFAIL = []string{
	` ####### #####  ## ##      `,
	` ##     ##   ## ## ##      `,
	` #####  ####### ## ##      `,
	` ##     ##   ## ## ##      `,
	` ##     ##   ## ## ####### `,
}

func PrintVerdictBanner(label string, verdict string, passed, failed, skipped int, elapsed string) {
	bg := color(ansiBgOK)
	reset := color(ansiReset)
	art := asciiPASS
	if verdict != "PASS" {
		bg = color(ansiBgNG)
		art = asciiFAIL
	}

	pad := func(s string) string {
		w := 0
		for range s {
			w++
		}
		if w < bannerWidth {
			return s + strings.Repeat(" ", bannerWidth-w)
		}
		return s
	}

	blank := strings.Repeat(" ", bannerWidth)
	info := pad(fmt.Sprintf("  %s  %dP / %dF / %dS  %s", label, passed, failed, skipped, elapsed))

	fmt.Printf("\n%s%s%s\n", bg, blank, reset)
	for _, line := range art {
		fmt.Printf("%s%s%s\n", bg, pad(line), reset)
	}
	fmt.Printf("%s%s%s\n", bg, blank, reset)
	fmt.Printf("%s%s%s\n", bg, info, reset)
	fmt.Printf("%s%s%s\n\n", bg, blank, reset)
}

func PrintNextSteps(verdict string, runDir string, reportPath string, serial string) {
	if verdict == "PASS" {
		fmt.Printf("%s%s  [PASS] UNIT PASSED -- ready for next station%s\n", color(ansiGreen), color(ansiBold), color(ansiReset))
	} else {
		fmt.Printf("%s%s  [FAIL] UNIT FAILED -- set aside for review%s\n", color(ansiRed), color(ansiBold), color(ansiReset))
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
