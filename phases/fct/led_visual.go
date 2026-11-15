package fct

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"time"

	"omi-test-station/station"
)

type ledColor struct {
	index  int
	name   string
	testID string
}

var ledColors = []ledColor{
	{0, "red", "led_red_visual"},
	{1, "green", "led_green_visual"},
	{2, "blue", "led_blue_visual"},
}

func runLEDVisualTest(ctx *station.RunContext) []station.TestResult {
	cam := ctx.Instruments.Camera
	if cam == nil || !cam.IsOpen() {
		return nil
	}

	fmt.Println("\n--- LED Visual Verification (camera) ---")

	var results []station.TestResult

	sendLEDCmd(ctx.UARTPort, ctx.Baud, "led off 0")
	sendLEDCmd(ctx.UARTPort, ctx.Baud, "led off 1")
	sendLEDCmd(ctx.UARTPort, ctx.Baud, "led off 2")
	time.Sleep(300 * time.Millisecond)

	baselinePath := filepath.Join(ctx.RunDir, "led_off.jpg")
	baselineFrame, err := station.CaptureAndDecode(cam, baselinePath)
	if err != nil {
		fmt.Printf("  LED baseline capture failed: %v\n", err)
		return nil
	}
	for _, led := range ledColors {
		t0 := time.Now()

		sendLEDCmd(ctx.UARTPort, ctx.Baud, fmt.Sprintf("led on %d", led.index))
		time.Sleep(500 * time.Millisecond)

		imgPath := filepath.Join(ctx.RunDir, fmt.Sprintf("led_%s.jpg", led.name))
		frame, err := station.CaptureAndDecode(cam, imgPath)

		sendLEDCmd(ctx.UARTPort, ctx.Baud, fmt.Sprintf("led off %d", led.index))

		durMs := int(time.Since(t0).Milliseconds())

		if err != nil {
			results = append(results, station.TestResult{
				TestID: led.testID, Verdict: "FAIL",
				Detail: fmt.Sprintf("capture failed: %v", err),
				Group:  "LED Visual", DurationMs: durMs,
			})
			continue
		}

		analysis := station.AnalyzeLEDFrame(baselineFrame, frame)

		var verdict string
		detail := analysis.Detail()
		if !analysis.IsLEDOn() {
			verdict = "FAIL"
			detail += " — LED not detected"
		} else if !analysis.IsColor(map[string]string{"red": "R", "green": "G", "blue": "B"}[led.name]) {
			verdict = "FAIL"
			detail += fmt.Sprintf(" — %s not dominant", led.name)
		} else {
			verdict = "PASS"
		}

		results = append(results, station.TestResult{
			TestID:     led.testID,
			Verdict:    verdict,
			Measured:   analysis.Brightness,
			LowerLimit: station.LEDBrightnessThreshold,
			UpperLimit: "",
			Comparator: "GTE",
			Units:      "delta",
			Detail:     detail,
			Group:      "LED Visual",
			DurationMs: durMs,
		})

		fmt.Printf("  %s: %s (brightness=%.0f, R=%d G=%d B=%d)\n",
			led.name, verdict, analysis.Brightness, analysis.FrameR, analysis.FrameG, analysis.FrameB)
	}

	return results
}

func sendLEDCmd(port string, baud int, cmd string) {
	if port == "" {
		return
	}
	pyScript := fmt.Sprintf(`
import serial, time
s = serial.Serial(%q, %d, timeout=2)
s.dtr = False
s.rts = False
time.sleep(0.1)
s.read(s.in_waiting)
s.write(b'%s\r\n')
time.sleep(0.3)
s.read(s.in_waiting)
s.close()
`, port, baud, cmd)
	exec.Command("python3", "-I", "-c", pyScript).Run()
}
