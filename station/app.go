package station

import (
	"fmt"
	"strings"
)

func CmdGuide() {
	phase := ActivePhase()
	bin := phase.BinaryName
	if bin == "" {
		bin = "omi-fct"
	}
	info := GetPhaseInfo()

	fmt.Printf("%s %s — STATION GUIDE\n\n", bin, VersionString())

	// Quick start — always show
	fmt.Println("QUICK START")
	steps := guideSetupSteps(info)
	for i, s := range steps {
		fmt.Printf("  %d. %s\n", i+1, s)
	}
	fmt.Printf("  %d. %s run\n", len(steps)+1, bin)
	fmt.Println()

	// What this binary does
	fmt.Println("WHAT THIS BINARY DOES")
	if len(GetRegisteredPhases()) > 1 {
		var names []string
		for _, p := range GetRegisteredPhases() {
			names = append(names, p.Info().FullName)
		}
		fmt.Printf("  %s\n", strings.Join(names, " → "))
	} else {
		fmt.Printf("  %s\n", phase.FullName)
	}
	if info != nil {
		fmt.Print("  Requires: ")
		fmt.Println(strings.Join(guideRequiredList(info.Capabilities), ", "))
		if opt := guideOptionalList(info.Capabilities); len(opt) > 0 {
			fmt.Print("  Optional: ")
			fmt.Println(strings.Join(opt, ", "))
		}
	}
	fmt.Println()

	// Check setup
	fmt.Println("CHECK SETUP")
	fmt.Printf("  %s doctor\n\n", bin)

	// Phone section — only if BLE, speaker, or camera is used
	if info != nil && (info.Capabilities.BLE != NotNeeded || info.Capabilities.AudioOutput != NotNeeded || info.Capabilities.Camera != NotNeeded) {
		fmt.Println("PHONE SETUP")
		fmt.Println("  Phone provides BLE + speaker + camera via companion app.")
		fmt.Println("  1. Enable USB debugging (Settings > Developer Options)")
		fmt.Println("  2. Connect phone via USB, accept debugging prompt")
		fmt.Printf("  3. %s run\n", bin)
		fmt.Println("  Companion app auto-installs. All instruments route through it.")
		fmt.Printf("  Multiple phones: %s run --speaker android:adb:SERIAL\n", bin)
		fmt.Println()

		fmt.Println("HOST MODE (no phone)")
		fmt.Printf("  %s run --ble native --speaker native\n", bin)
		fmt.Println("  No camera without phone. Host speakers may be far from DUT.")
		fmt.Println()
	}

	// Camera calibration — only if camera is used
	if info != nil && info.Capabilities.Camera != NotNeeded {
		fmt.Println("CAMERA CALIBRATION")
		fmt.Println("  1. Mount phone above jig, camera facing down")
		fmt.Printf("  2. %s calibrate --phone\n", bin)
		fmt.Println("  Captures image, sends to platform API for board detection.")
		fmt.Println("  Outputs: align_<ts>.jpg (raw) + align_<ts>_annotated.jpg")
		fmt.Println("  Annotated image shows: detected circle, center offset, direction.")
		fmt.Println("  Result: PASS (centered), FAIL (low confidence), or adjust direction.")
		fmt.Printf("  Save: %s calibrate --phone  (auto-saves to user config dir)\n", bin)
		fmt.Println()
	}

	// Programmer section — only if programmer is used
	if info != nil && info.Capabilities.Programmer == Required {
		fmt.Println("MULTIPLE J-LINK PROBES")
		fmt.Printf("  %s run --programmer jlink:SERIAL\n", bin)
		fmt.Printf("  Find serials: %s doctor\n", bin)
		fmt.Println()
	}

	// Flags
	fmt.Println("FLAGS")
	if info != nil && info.Capabilities.Programmer == Required {
		fmt.Println("  --no-flash          Skip firmware flash")
	}
	fmt.Println("  --no-upload         Skip result upload")
	fmt.Println("  --no-encrypt        Skip encryption")
	if info != nil && (info.Capabilities.BLE != NotNeeded || info.Capabilities.AudioOutput != NotNeeded) {
		fmt.Println("  --phone             Use phone for BLE + speaker + camera")
	}
	fmt.Println("  --dut-id ID         Override device ID")
	fmt.Println("  --output DIR        Custom output directory")
	fmt.Println("  --config F          Load config file")
	if info != nil && info.Capabilities.Programmer == Required {
		fmt.Println("  --programmer SN     Select J-Link probe")
	}
	fmt.Println()

	// Troubleshooting — only relevant items
	fmt.Println("TROUBLESHOOTING")
	if info != nil && info.Capabilities.Programmer == Required {
		fmt.Println("  No J-Link         Check USB cable, try another port. nrfjprog --ids")
	}
	if info != nil && info.Capabilities.UART == Required {
		fmt.Printf("  UART hung         nrfjprog --reset, then %s run --no-flash\n", bin)
	}
	if info != nil && (info.Capabilities.BLE != NotNeeded || info.Capabilities.AudioOutput != NotNeeded) {
		fmt.Println("  App unreachable   Unlock phone, check USB debugging. adb devices")
	}
	if info != nil && info.Capabilities.Camera != NotNeeded {
		fmt.Println("  No board (cal)    Check lighting, camera sees silver ring")
	}
	fmt.Println("  No platform       Binary needs ANF_TOKEN. Contact build provider")
	fmt.Println()

	// Commands
	fmt.Println("COMMANDS")
	fmt.Printf("  %s run          Flash > test > encrypt > upload\n", bin)
	fmt.Printf("  %s doctor       Check prerequisites\n", bin)
	if info != nil && info.Capabilities.Camera != NotNeeded {
		fmt.Printf("  %s calibrate    Camera alignment\n", bin)
	}
	fmt.Printf("  %s describe     Binary contents + firmware\n", bin)
	fmt.Printf("  %s guide        This guide\n", bin)
	fmt.Printf("  %s info         Station identity\n", bin)
	fmt.Printf("  %s ports        Serial ports\n", bin)
	fmt.Printf("  %s version      Version\n", bin)
}

func guideSetupSteps(info *PhaseInfo) []string {
	var steps []string
	if info == nil {
		return []string{"Plug J-Link into USB", "Place DUT in jig"}
	}
	caps := info.Capabilities
	if caps.Programmer == Required {
		steps = append(steps, "Plug J-Link into USB")
	}
	if caps.BLE != NotNeeded || caps.AudioOutput != NotNeeded || caps.Camera != NotNeeded {
		steps = append(steps, "Connect Android phone via USB")
	}
	steps = append(steps, "Place DUT in jig")
	return steps
}

func guideRequiredList(caps Capabilities) []string {
	var out []string
	if caps.Programmer == Required {
		out = append(out, "J-Link")
	}
	if caps.UART == Required {
		out = append(out, "UART")
	}
	if caps.BLE == Required {
		out = append(out, "BLE")
	}
	if caps.AudioOutput == Required {
		out = append(out, "Speaker")
	}
	if caps.Camera == Required {
		out = append(out, "Camera")
	}
	return out
}

func guideOptionalList(caps Capabilities) []string {
	var out []string
	if caps.BLE == Optional {
		out = append(out, "BLE")
	}
	if caps.AudioOutput == Optional {
		out = append(out, "Speaker")
	}
	if caps.Camera == Optional {
		out = append(out, "Camera")
	}
	return out
}

// PrintInfo and VersionString are provided by the SDK via dot-import.
