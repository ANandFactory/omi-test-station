package station

import (
	"fmt"
	"image"
	"image/jpeg"
	"math"
	"os"
)

type LEDAnalysis struct {
	Brightness float64
	DeltaR     int
	DeltaG     int
	DeltaB     int
	FrameR     uint8
	FrameG     uint8
	FrameB     uint8
	BaseR      uint8
	BaseG      uint8
	BaseB      uint8
	Dominant   string
}

func AnalyzeLEDFrame(baseline, frame image.Image) LEDAnalysis {
	baseR, baseG, baseB, frameR, frameG, frameB := FindBrightestROI(baseline, frame)
	dr := int(frameR) - int(baseR)
	dg := int(frameG) - int(baseG)
	db := int(frameB) - int(baseB)
	brightness := math.Sqrt(float64(dr*dr) + float64(dg*dg) + float64(db*db))

	return LEDAnalysis{
		Brightness: brightness,
		DeltaR:     dr, DeltaG: dg, DeltaB: db,
		FrameR: frameR, FrameG: frameG, FrameB: frameB,
		BaseR: baseR, BaseG: baseG, BaseB: baseB,
		Dominant: maxColorChannel(dr, dg, db),
	}
}

func (a LEDAnalysis) Detail() string {
	return fmt.Sprintf("R=%d G=%d B=%d (base R=%d G=%d B=%d, delta R=%+d G=%+d B=%+d, brightness=%.0f, dominant=%s)",
		a.FrameR, a.FrameG, a.FrameB, a.BaseR, a.BaseG, a.BaseB,
		a.DeltaR, a.DeltaG, a.DeltaB, a.Brightness, a.Dominant)
}

const LEDBrightnessThreshold = 30.0

func (a LEDAnalysis) IsLEDOn() bool {
	return a.Brightness >= LEDBrightnessThreshold
}

func (a LEDAnalysis) IsColor(expected string) bool {
	if !a.IsLEDOn() {
		return false
	}
	return a.Dominant == expected
}

func CaptureAndDecode(cam Camera, path string) (image.Image, error) {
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

func maxColorChannel(dr, dg, db int) string {
	if dr >= dg && dr >= db {
		return "R"
	}
	if dg >= dr && dg >= db {
		return "G"
	}
	return "B"
}

// FindBrightestROI scans for the image region with the largest brightness
// change between baseline and frame. Divides the image into an 8x6 grid and
// returns the average RGB of both baseline and frame at the cell with
// maximum brightness delta.
func FindBrightestROI(baseline, frame image.Image) (baseR, baseG, baseB, frameR, frameG, frameB uint8) {
	bounds := frame.Bounds()
	w := bounds.Dx()
	h := bounds.Dy()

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
