package station

import (
	"fmt"
	"image"
	"path/filepath"
	"time"
)

// RunLEDSystemTest validates production firmware LED states using camera capture.
// Production firmware LED behavior is state-driven (not shell-controllable):
//   - Advertising: breathing blue
//   - BLE connected: solid blue
//
// The test captures a baseline before BLE connect, then captures during the
// connected state and verifies the LED is on with blue-dominant color.
func RunLEDSystemTest(ctx *RunContext, bleConnected bool) []TestResult {
	cam := ctx.Instruments.Camera
	if cam == nil || !cam.IsOpen() {
		fmt.Println("  LED visual test: SKIP — no camera available")
		return []TestResult{{
			TestID:  "led_prod_connected",
			Verdict: "SKIP",
			Detail:  "camera instrument not available",
			Group:   "LED Visual",
		}}
	}

	fmt.Println("\n--- LED Visual Verification (production firmware) ---")

	var results []TestResult

	if !bleConnected {
		results = append(results, TestResult{
			TestID:  "led_prod_connected",
			Verdict: "SKIP",
			Detail:  "BLE not connected — cannot verify connected LED state",
			Group:   "LED Visual",
		})
		return results
	}

	results = append(results, runConnectedLEDTest(ctx, cam)...)

	return results
}

// RunLEDBaselineCapture captures the LED-off baseline image.
// Call this BEFORE BLE connection when the device is in a known LED-off or
// dim state (e.g. right after reset, before advertising starts).
func RunLEDBaselineCapture(ctx *RunContext) (image.Image, error) {
	cam := ctx.Instruments.Camera
	if cam == nil || !cam.IsOpen() {
		return nil, fmt.Errorf("camera not available")
	}

	baselinePath := filepath.Join(ctx.RunDir, "led_baseline.jpg")
	baseline, err := CaptureAndDecode(cam, baselinePath)
	if err != nil {
		return nil, fmt.Errorf("baseline capture: %w", err)
	}
	fmt.Printf("  LED baseline captured: %s\n", baselinePath)
	return baseline, nil
}

func runConnectedLEDTest(ctx *RunContext, cam Camera) []TestResult {
	t0 := time.Now()

	baselinePath := filepath.Join(ctx.RunDir, "led_baseline.jpg")
	baseline, err := CaptureAndDecode(cam, baselinePath)
	if err != nil {
		// Try to use an existing baseline if we can't capture a new one
		fmt.Printf("  Warning: fresh baseline capture failed: %v\n", err)
		return []TestResult{{
			TestID:     "led_prod_connected",
			Verdict:    "FAIL",
			Detail:     fmt.Sprintf("baseline capture failed: %v", err),
			Group:      "LED Visual",
			DurationMs: int(time.Since(t0).Milliseconds()),
		}}
	}

	// Wait for LED to stabilize in connected state
	time.Sleep(500 * time.Millisecond)

	connectedPath := filepath.Join(ctx.RunDir, "led_connected.jpg")
	frame, err := CaptureAndDecode(cam, connectedPath)
	if err != nil {
		return []TestResult{{
			TestID:     "led_prod_connected",
			Verdict:    "FAIL",
			Detail:     fmt.Sprintf("connected-state capture failed: %v", err),
			Group:      "LED Visual",
			DurationMs: int(time.Since(t0).Milliseconds()),
		}}
	}

	analysis := AnalyzeLEDFrame(baseline, frame)
	durMs := int(time.Since(t0).Milliseconds())

	var verdict, detail string
	detail = analysis.Detail()

	if !analysis.IsLEDOn() {
		verdict = "FAIL"
		detail += " — LED not detected during BLE connected state"
	} else if !analysis.IsColor("B") {
		verdict = "FAIL"
		detail += " — expected blue-dominant during BLE connected state"
	} else {
		verdict = "PASS"
	}

	fmt.Printf("  connected LED: %s (brightness=%.0f, dominant=%s, R=%d G=%d B=%d)\n",
		verdict, analysis.Brightness, analysis.Dominant, analysis.FrameR, analysis.FrameG, analysis.FrameB)

	return []TestResult{{
		TestID:     "led_prod_connected",
		Verdict:    verdict,
		Measured:   analysis.Brightness,
		LowerLimit: LEDBrightnessThreshold,
		UpperLimit: "",
		Comparator: "GTE",
		Units:      "delta",
		Detail:     detail,
		Group:      "LED Visual",
		DurationMs: durMs,
	}}
}
