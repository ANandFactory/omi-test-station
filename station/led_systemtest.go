package station

import (
	"fmt"
	"path/filepath"
	"time"
)

// RunLEDSystemTest validates production firmware LED states using camera capture.
// Production firmware LED behavior is state-driven (not shell-controllable):
//   - Advertising: breathing blue
//   - BLE connected: solid blue
//
// The test resets the device to capture a LED-off baseline during early boot,
// then waits for the device to boot and enter advertising state, and verifies
// the LED is on with blue-dominant color.
func RunLEDSystemTest(ctx *RunContext, flashOK bool) []TestResult {
	cam := ctx.Instruments.Camera
	if cam == nil || !cam.IsOpen() {
		fmt.Println("  LED visual test: SKIP — no camera available")
		return []TestResult{{
			TestID:  "led_prod_blue",
			Verdict: "SKIP",
			Detail:  "camera instrument not available",
			Group:   "LED Visual",
		}}
	}

	fmt.Println("\n--- LED Visual Verification (production firmware) ---")

	if !flashOK {
		return []TestResult{{
			TestID:  "led_prod_blue",
			Verdict: "SKIP",
			Detail:  "golden flash failed — cannot verify LED",
			Group:   "LED Visual",
		}}
	}

	return runProductionLEDTest(ctx, cam)
}

func runProductionLEDTest(ctx *RunContext, cam Camera) []TestResult {
	t0 := time.Now()

	// Reset device so LEDs are off during early boot
	if ctx.Instruments.Programmer != nil {
		fmt.Println("  Resetting device for LED-off baseline...")
		ctx.Instruments.Programmer.Reset()
		time.Sleep(1 * time.Second)
	}

	baselinePath := filepath.Join(ctx.RunDir, "led_baseline.jpg")
	baseline, err := CaptureAndDecode(cam, baselinePath)
	if err != nil {
		fmt.Printf("  Warning: baseline capture failed: %v\n", err)
		return []TestResult{{
			TestID:     "led_prod_blue",
			Verdict:    "FAIL",
			Detail:     fmt.Sprintf("baseline capture failed: %v", err),
			Group:      "LED Visual",
			DurationMs: int(time.Since(t0).Milliseconds()),
		}}
	}
	fmt.Println("  LED-off baseline captured")

	// Wait for device to boot and enter advertising state (breathing blue LED)
	fmt.Println("  Waiting 15s for device to boot and show LED...")
	time.Sleep(15 * time.Second)

	framePath := filepath.Join(ctx.RunDir, "led_advertising.jpg")
	frame, err := CaptureAndDecode(cam, framePath)
	if err != nil {
		return []TestResult{{
			TestID:     "led_prod_blue",
			Verdict:    "FAIL",
			Detail:     fmt.Sprintf("advertising-state capture failed: %v", err),
			Group:      "LED Visual",
			DurationMs: int(time.Since(t0).Milliseconds()),
		}}
	}

	analysis := AnalyzeLEDFrame(baseline, frame)
	durMs := int(time.Since(t0).Milliseconds())

	var verdict string
	detail := analysis.Detail()

	if !analysis.IsLEDOn() {
		verdict = "FAIL"
		detail += " — LED not detected in advertising state"
	} else if !analysis.IsColor("B") {
		verdict = "FAIL"
		detail += " — expected blue-dominant in advertising state"
	} else {
		verdict = "PASS"
	}

	fmt.Printf("  production LED: %s (brightness=%.0f, dominant=%s, R=%d G=%d B=%d)\n",
		verdict, analysis.Brightness, analysis.Dominant, analysis.FrameR, analysis.FrameG, analysis.FrameB)

	var attachments []Attachment
	boardRadius := 0
	if ctx.VisionCalibration != nil {
		boardRadius = ctx.VisionCalibration.BoardRadiusPx
	}
	annotated := AnnotateLEDCapture(frame, analysis, boardRadius)
	annPath := filepath.Join(ctx.RunDir, "led_advertising_annotated.jpg")
	if err := SaveAnnotatedJPEG(annotated, annPath); err == nil {
		attachments = append(attachments, Attachment{
			Type: "image/jpeg",
			Name: "led_advertising_annotated.jpg",
			Data: "led_advertising_annotated.jpg",
		})
	}

	return []TestResult{{
		TestID:      "led_prod_blue",
		Verdict:     verdict,
		Measured:    analysis.Brightness,
		LowerLimit:  LEDBrightnessThreshold,
		UpperLimit:  "",
		Comparator:  "GTE",
		Units:       "delta",
		Detail:      detail,
		Group:       "LED Visual",
		DurationMs:  durMs,
		Attachments: attachments,
	}}
}
