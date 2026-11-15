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

const (
	OmiBoardDiameterMM = 29
	OmiLEDSizeMM       = 3
	Pixel7aFoVDeg      = 77.0
)

// LEDCropPercent calculates the center crop percentage for LED detection
// given the camera-to-device distance in mm. Frames the board with ~2x margin.
func LEDCropPercent(distanceMM int) int {
	if distanceMM <= 0 {
		return 30
	}
	fovMM := 2.0 * float64(distanceMM) * math.Tan(Pixel7aFoVDeg/2.0*math.Pi/180.0)
	targetMM := float64(OmiBoardDiameterMM) * 2.0
	crop := int(targetMM / fovMM * 100)
	if crop < 5 {
		crop = 5
	}
	if crop > 80 {
		crop = 80
	}
	return crop
}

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
	ar, ag, ab := dr, dg, db
	if ar < 0 {
		ar = -ar
	}
	if ag < 0 {
		ag = -ag
	}
	if ab < 0 {
		ab = -ab
	}
	if ab > ar && ab > ag {
		return "B"
	}
	if ag > ar && ag > ab {
		return "G"
	}
	if ar > ag && ar > ab {
		return "R"
	}
	if dr > dg && dr > db {
		return "R"
	}
	if dg > dr && dg > db {
		return "G"
	}
	if db > dr && db > dg {
		return "B"
	}
	return "R"
}

// FindBrightestROI finds the LED region by locating the peak brightness delta
// pixel, then averaging a small neighborhood around it. Works reliably
// regardless of LED size or camera distance.
func FindBrightestROI(baseline, frame image.Image) (baseR, baseG, baseB, frameR, frameG, frameB uint8) {
	bounds := frame.Bounds()
	w := bounds.Dx()
	h := bounds.Dy()

	const stride = 4
	bestDelta := 0.0
	bestX := bounds.Min.X + w/2
	bestY := bounds.Min.Y + h/2

	for y := bounds.Min.Y; y < bounds.Max.Y; y += stride {
		for x := bounds.Min.X; x < bounds.Max.X; x += stride {
			br, bg, bb, _ := baseline.At(x, y).RGBA()
			fr, fg, fb, _ := frame.At(x, y).RGBA()
			dr := float64(fr>>8) - float64(br>>8)
			dg := float64(fg>>8) - float64(bg>>8)
			db := float64(fb>>8) - float64(bb>>8)
			delta := dr*dr + dg*dg + db*db
			if delta > bestDelta {
				bestDelta = delta
				bestX = x
				bestY = y
			}
		}
	}

	const neighborhood = 16
	var bsR, bsG, bsB, fsR, fsG, fsB uint64
	var count uint64
	for y := bestY - neighborhood; y <= bestY+neighborhood; y++ {
		for x := bestX - neighborhood; x <= bestX+neighborhood; x++ {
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
