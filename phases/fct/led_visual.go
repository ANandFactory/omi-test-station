package fct

import (
	"fmt"
	"image"
	"image/jpeg"
	"math"
	"os"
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
	baselineFrame, err := captureAndSave(cam, baselinePath)
	if err != nil {
		fmt.Printf("  LED baseline capture failed: %v\n", err)
		return nil
	}
	for _, led := range ledColors {
		t0 := time.Now()

		sendLEDCmd(ctx.UARTPort, ctx.Baud, fmt.Sprintf("led on %d", led.index))
		time.Sleep(500 * time.Millisecond)

		imgPath := filepath.Join(ctx.RunDir, fmt.Sprintf("led_%s.jpg", led.name))
		frame, err := captureAndSave(cam, imgPath)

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

		baseR, baseG, baseB, r, g, b := findBrightestROI(baselineFrame, frame)
		dr := float64(r) - float64(baseR)
		dg := float64(g) - float64(baseG)
		db := float64(b) - float64(baseB)
		brightness := math.Sqrt(dr*dr + dg*dg + db*db)

		verdict, detail := analyzeLEDColor(led.name, r, g, b, baseR, baseG, baseB, brightness)
		measured := int(brightness)

		results = append(results, station.TestResult{
			TestID:     led.testID,
			Verdict:    verdict,
			Measured:   float64(measured),
			LowerLimit: 30,
			UpperLimit: "",
			Comparator: "GTE",
			Units:      "delta",
			Detail:     detail,
			Group:      "LED Visual",
			DurationMs: durMs,
		})

		fmt.Printf("  %s: %s (brightness=%.0f, R=%d G=%d B=%d)\n",
			led.name, verdict, brightness, r, g, b)
	}

	return results
}

func analyzeLEDColor(name string, r, g, b, baseR, baseG, baseB uint8, brightness float64) (string, string) {
	dr := int(r) - int(baseR)
	dg := int(g) - int(baseG)
	db := int(b) - int(baseB)

	detail := fmt.Sprintf("R=%d G=%d B=%d (base R=%d G=%d B=%d, delta R=%+d G=%+d B=%+d, brightness=%.0f)",
		r, g, b, baseR, baseG, baseB, dr, dg, db, brightness)

	if brightness < 30 {
		return "FAIL", detail + " — LED not detected"
	}

	dominant := maxChannel(dr, dg, db)

	switch name {
	case "red":
		if dominant == "R" && dr > dg && dr > db {
			return "PASS", detail
		}
		return "FAIL", detail + " — red not dominant"
	case "green":
		if dominant == "G" && dg > dr && dg > db {
			return "PASS", detail
		}
		return "FAIL", detail + " — green not dominant"
	case "blue":
		if dominant == "B" && db > dr && db > dg {
			return "PASS", detail
		}
		return "FAIL", detail + " — blue not dominant"
	}
	return "FAIL", detail
}

func maxChannel(dr, dg, db int) string {
	if dr >= dg && dr >= db {
		return "R"
	}
	if dg >= dr && dg >= db {
		return "G"
	}
	return "B"
}

func captureAndSave(cam station.Camera, path string) (image.Image, error) {
	if err := cam.CaptureToFile(path); err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return jpeg.Decode(f)
}

const (
	omiDiameterMM = 25.5
	// Fraction of the shorter image dimension that the Omi device occupies.
	// Tunable per jig setup. 0.4 means device fills ~40% of the frame.
	deviceFrameFraction = 0.4
)

// deviceROI averages RGB within a circular mask sized to the Omi device.
// The device is a 25.5mm circular disc; LED light exits around its equator
// via a translucent light pipe. Two RGB LEDs (D2, D7) sit ~1.4mm from
// board center, 2.85mm apart, piping light to the equator ring.
func deviceROI(img image.Image) (uint8, uint8, uint8) {
	bounds := img.Bounds()
	w := bounds.Dx()
	h := bounds.Dy()

	shorter := w
	if h < shorter {
		shorter = h
	}
	devicePx := int(float64(shorter) * deviceFrameFraction)
	radius := devicePx / 2
	if radius < 10 {
		radius = 10
	}

	cx := bounds.Min.X + w/2
	cy := bounds.Min.Y + h/2
	r2 := radius * radius

	var sumR, sumG, sumB uint64
	var count uint64

	for y := cy - radius; y <= cy+radius; y++ {
		for x := cx - radius; x <= cx+radius; x++ {
			dx := x - cx
			dy := y - cy
			if dx*dx+dy*dy > r2 {
				continue
			}
			if x < bounds.Min.X || x >= bounds.Max.X || y < bounds.Min.Y || y >= bounds.Max.Y {
				continue
			}
			r, g, b, _ := img.At(x, y).RGBA()
			sumR += uint64(r >> 8)
			sumG += uint64(g >> 8)
			sumB += uint64(b >> 8)
			count++
		}
	}

	if count == 0 {
		return 0, 0, 0
	}
	return uint8(sumR / count), uint8(sumG / count), uint8(sumB / count)
}

// findBrightestROI scans for the image region with the largest brightness
// change between baseline and frame. Divides the image into a grid and
// returns the average RGB of both baseline and frame at the cell with
// maximum brightness delta.
func findBrightestROI(baseline, frame image.Image) (baseR, baseG, baseB, frameR, frameG, frameB uint8) {
	bounds := frame.Bounds()
	w := bounds.Dx()
	h := bounds.Dy()

	// Grid: divide into 8x6 cells, find cell with max brightness change
	const cols, rows = 8, 6
	cellW := w / cols
	cellH := h / rows

	bestDelta := 0.0
	bestCX, bestCY := w/2, h/2

	for row := 0; row < rows; row++ {
		for col := 0; col < cols; col++ {
			x0 := bounds.Min.X + col*cellW
			y0 := bounds.Min.Y + row*cellH
			x1 := x0 + cellW
			y1 := y0 + cellH

			var bR, bG, bB, fR, fG, fB uint64
			var n uint64
			for y := y0; y < y1; y += 4 {
				for x := x0; x < x1; x += 4 {
					br, bg, bb, _ := baseline.At(x, y).RGBA()
					fr, fg, fb, _ := frame.At(x, y).RGBA()
					bR += uint64(br >> 8)
					bG += uint64(bg >> 8)
					bB += uint64(bb >> 8)
					fR += uint64(fr >> 8)
					fG += uint64(fg >> 8)
					fB += uint64(fb >> 8)
					n++
				}
			}
			if n == 0 {
				continue
			}
			dr := float64(fR)/float64(n) - float64(bR)/float64(n)
			dg := float64(fG)/float64(n) - float64(bG)/float64(n)
			db := float64(fB)/float64(n) - float64(bB)/float64(n)
			delta := math.Sqrt(dr*dr + dg*dg + db*db)

			if delta > bestDelta {
				bestDelta = delta
				bestCX = x0 + cellW/2
				bestCY = y0 + cellH/2
			}
		}
	}

	// Average the winning cell area in both baseline and LED-on frame
	radius := cellW / 2
	if cellH/2 < radius {
		radius = cellH / 2
	}
	var bsR, bsG, bsB, fsR, fsG, fsB uint64
	var count uint64
	for y := bestCY - radius; y <= bestCY+radius; y++ {
		for x := bestCX - radius; x <= bestCX+radius; x++ {
			if x < bounds.Min.X || x >= bounds.Max.X || y < bounds.Min.Y || y >= bounds.Max.Y {
				continue
			}
			br, bg, bb, _ := baseline.At(x, y).RGBA()
			bsR += uint64(br >> 8)
			bsG += uint64(bg >> 8)
			bsB += uint64(bb >> 8)
			fr, fg, fb, _ := frame.At(x, y).RGBA()
			fsR += uint64(fr >> 8)
			fsG += uint64(fg >> 8)
			fsB += uint64(fb >> 8)
			count++
		}
	}
	if count == 0 {
		return 0, 0, 0, 0, 0, 0
	}
	return uint8(bsR / count), uint8(bsG / count), uint8(bsB / count),
		uint8(fsR / count), uint8(fsG / count), uint8(fsB / count)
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
