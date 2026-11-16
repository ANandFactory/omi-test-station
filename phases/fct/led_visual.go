package fct

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"omi-test-station/station"
)

type ledColor struct {
	index  int
	name   string
	expect string
	testID string
}

var ledColors = []ledColor{
	{0, "red", "R", "led_red_visual"},
	{1, "green", "G", "led_green_visual"},
	{2, "blue", "B", "led_blue_visual"},
}

func runLEDVisualTest(ctx *station.RunContext) []station.TestResult {
	cam := ctx.Instruments.Camera
	if cam == nil || !cam.IsOpen() {
		return nil
	}

	fmt.Println("\n--- LED Visual Verification (camera) ---")

	if ctx.Instruments.Programmer != nil {
		fmt.Println("  Resetting device for fresh UART shell...")
		ctx.Instruments.Programmer.Reset()
		time.Sleep(3 * time.Second)
	}

	if err := ctx.ReprobeUART(); err != nil {
		fmt.Printf("  UART re-probe failed: %v\n", err)
	}

	resp := sendLEDCmdBatch(ctx.UARTPort, ctx.Baud, []string{
		"led off 0", "led off 1", "led off 2",
	})
	if resp == "" {
		fmt.Println("  UART not responding — LED commands not delivered")
	}
	time.Sleep(500 * time.Millisecond)

	baselinePath := filepath.Join(ctx.RunDir, "led_off.jpg")
	baselineFrame, err := station.CaptureAndDecode(cam, baselinePath)
	if err != nil {
		fmt.Printf("  LED baseline capture failed: %v\n", err)
		return nil
	}

	var results []station.TestResult
	for _, led := range ledColors {
		t0 := time.Now()

		onCmd := fmt.Sprintf("led on %d", led.index)
		offCmd := fmt.Sprintf("led off %d", led.index)
		cmdResp := sendLEDCmdBatch(ctx.UARTPort, ctx.Baud, []string{onCmd})
		time.Sleep(500 * time.Millisecond)

		imgPath := filepath.Join(ctx.RunDir, fmt.Sprintf("led_%s.jpg", led.name))
		frame, err := station.CaptureAndDecode(cam, imgPath)

		sendLEDCmdBatch(ctx.UARTPort, ctx.Baud, []string{offCmd})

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

		var verdict, detail string
		if cmdResp == "" {
			verdict = "FAIL"
			detail = "UART not responding — LED command not delivered"
		} else if !analysis.IsLEDOn() {
			verdict = "FAIL"
			detail = fmt.Sprintf("LED not detected (%s)", analysis.Detail())
		} else if !analysis.IsColor(led.expect) {
			verdict = "FAIL"
			detail = fmt.Sprintf("Expected %s dominant, got %s (%s)", led.expect, analysis.Dominant, analysis.Detail())
		} else {
			verdict = "PASS"
			detail = analysis.Detail()
		}

		var attachments []station.Attachment
		boardRadius := 0
		if ctx.VisionCalibration != nil {
			boardRadius = ctx.VisionCalibration.BoardRadiusPx
		}
		annotated := station.AnnotateLEDCapture(frame, analysis, boardRadius)
		annPath := filepath.Join(ctx.RunDir, fmt.Sprintf("led_%s_annotated.jpg", led.name))
		if err := station.SaveAnnotatedJPEG(annotated, annPath); err == nil {
			attachments = append(attachments, station.Attachment{
				Type: "image/jpeg",
				Name: fmt.Sprintf("led_%s_annotated.jpg", led.name),
				Data: fmt.Sprintf("led_%s_annotated.jpg", led.name),
			})
		}

		results = append(results, station.TestResult{
			TestID:      led.testID,
			Verdict:     verdict,
			Measured:    analysis.Brightness,
			LowerLimit:  station.LEDBrightnessThreshold,
			UpperLimit:  "",
			Comparator:  "GTE",
			Units:       "delta",
			Detail:      detail,
			Group:       "LED Visual",
			DurationMs:  durMs,
			Attachments: attachments,
		})

		fmt.Printf("  %s: %s (brightness=%.0f, dominant=%s)\n",
			led.name, verdict, analysis.Brightness, analysis.Dominant)
	}

	return results
}

func sendLEDCmdBatch(port string, baud int, cmds []string) string {
	if port == "" {
		return ""
	}
	var writes string
	for _, cmd := range cmds {
		writes += fmt.Sprintf("s.write(b'%s\\r\\n')\ntime.sleep(0.3)\n", cmd)
	}
	pyScript := fmt.Sprintf(`
import serial, time, sys
try:
    s = serial.Serial(%q, %d, timeout=2)
    s.dtr = False
    s.rts = False
    time.sleep(0.1)
    s.read(s.in_waiting)
    %s
    resp = s.read(s.in_waiting).decode('ascii', errors='replace')
    s.close()
    print(resp.strip())
except Exception as e:
    print("ERROR:" + str(e), file=sys.stderr)
`, port, baud, writes)
	out, err := exec.Command("python3", "-I", "-c", pyScript).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}
