package station

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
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
	PeakX      int
	PeakY      int
}

func AnalyzeLEDFrame(baseline, frame image.Image) LEDAnalysis {
	return AnalyzeLEDFrameInBounds(baseline, frame, frame.Bounds())
}

func AnalyzeLEDFrameInBounds(baseline, frame image.Image, roi image.Rectangle) LEDAnalysis {
	peak := findLEDPeak(baseline, frame, roi)
	dr := int(peak.frameR) - int(peak.baseR)
	dg := int(peak.frameG) - int(peak.baseG)
	db := int(peak.frameB) - int(peak.baseB)
	brightness := math.Sqrt(float64(dr*dr) + float64(dg*dg) + float64(db*db))

	return LEDAnalysis{
		Brightness: brightness,
		DeltaR:     dr, DeltaG: dg, DeltaB: db,
		FrameR: peak.frameR, FrameG: peak.frameG, FrameB: peak.frameB,
		BaseR: peak.baseR, BaseG: peak.baseG, BaseB: peak.baseB,
		Dominant: maxColorChannel(dr, dg, db),
		PeakX:    peak.x, PeakY: peak.y,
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

func FindBrightestROI(baseline, frame image.Image) (baseR, baseG, baseB, frameR, frameG, frameB uint8) {
	return FindBrightestROIInBounds(baseline, frame, frame.Bounds())
}

func FindBrightestROIInBounds(baseline, frame image.Image, roi image.Rectangle) (baseR, baseG, baseB, frameR, frameG, frameB uint8) {
	p := findLEDPeak(baseline, frame, roi)
	return p.baseR, p.baseG, p.baseB, p.frameR, p.frameG, p.frameB
}

type ledPeak struct {
	x, y                   int
	baseR, baseG, baseB    uint8
	frameR, frameG, frameB uint8
}

func findLEDPeak(baseline, frame image.Image, roi image.Rectangle) ledPeak {
	imgBounds := frame.Bounds()
	bounds := roi.Intersect(imgBounds)
	if bounds.Empty() {
		return ledPeak{}
	}

	const stride = 4
	bestDelta := 0.0
	bestX := bounds.Min.X + bounds.Dx()/2
	bestY := bounds.Min.Y + bounds.Dy()/2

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
			if x < imgBounds.Min.X || x >= imgBounds.Max.X || y < imgBounds.Min.Y || y >= imgBounds.Max.Y {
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
		return ledPeak{x: bestX, y: bestY}
	}
	return ledPeak{
		x: bestX, y: bestY,
		baseR: uint8(bsR / count), baseG: uint8(bsG / count), baseB: uint8(bsB / count),
		frameR: uint8(fsR / count), frameG: uint8(fsG / count), frameB: uint8(fsB / count),
	}
}

func AnnotateLEDCapture(frame image.Image, a LEDAnalysis, boardRadiusPx int) *image.RGBA {
	b := frame.Bounds()
	dst := image.NewRGBA(b)
	draw.Draw(dst, b, frame, b.Min, draw.Src)

	cx, cy := a.PeakX, a.PeakY

	if boardRadiusPx > 0 {
		drawCircleOnImage(dst, cx, cy, boardRadiusPx, color.RGBA{0, 255, 0, 200}, 3)
	}

	drawCircleOnImage(dst, cx, cy, 60, color.RGBA{255, 255, 0, 200}, 2)

	for i := -20; i <= 20; i++ {
		for t := -1; t <= 1; t++ {
			setPixelSafe(dst, cx+i, cy+t, color.RGBA{255, 0, 0, 255})
			setPixelSafe(dst, cx+t, cy+i, color.RGBA{255, 0, 0, 255})
		}
	}

	var verdictColor color.RGBA
	if a.IsLEDOn() {
		verdictColor = color.RGBA{0, 180, 0, 220}
	} else {
		verdictColor = color.RGBA{200, 0, 0, 220}
	}
	barH := b.Dy() / 40
	if barH < 10 {
		barH = 10
	}
	draw.Draw(dst, image.Rect(b.Min.X, b.Min.Y, b.Max.X, b.Min.Y+barH), &image.Uniform{verdictColor}, image.Point{}, draw.Over)

	var domColor color.RGBA
	switch a.Dominant {
	case "R":
		domColor = color.RGBA{255, 0, 0, 255}
	case "G":
		domColor = color.RGBA{0, 255, 0, 255}
	case "B":
		domColor = color.RGBA{0, 100, 255, 255}
	default:
		domColor = color.RGBA{128, 128, 128, 255}
	}
	swatchSize := b.Dx() / 20
	if swatchSize < 30 {
		swatchSize = 30
	}
	margin := swatchSize / 3
	swatchRect := image.Rect(b.Max.X-swatchSize-margin, b.Min.Y+barH+margin, b.Max.X-margin, b.Min.Y+barH+margin+swatchSize)
	draw.Draw(dst, swatchRect, &image.Uniform{domColor}, image.Point{}, draw.Src)
	drawRectOutline(dst, swatchRect, color.RGBA{255, 255, 255, 255}, 2)

	return dst
}

func SaveAnnotatedJPEG(dst *image.RGBA, path string) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return jpeg.Encode(f, dst, &jpeg.Options{Quality: 85})
}

func drawCircleOnImage(dst *image.RGBA, cx, cy, r int, c color.RGBA, thickness int) {
	for deg := 0.0; deg < 360; deg += 0.3 {
		rad := deg * math.Pi / 180
		for t := -thickness / 2; t <= thickness/2; t++ {
			px := int(float64(cx) + float64(r+t)*math.Cos(rad))
			py := int(float64(cy) + float64(r+t)*math.Sin(rad))
			setPixelSafe(dst, px, py, c)
		}
	}
}

func drawRectOutline(dst *image.RGBA, r image.Rectangle, c color.RGBA, thickness int) {
	for t := 0; t < thickness; t++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			setPixelSafe(dst, x, r.Min.Y+t, c)
			setPixelSafe(dst, x, r.Max.Y-1-t, c)
		}
		for y := r.Min.Y; y < r.Max.Y; y++ {
			setPixelSafe(dst, r.Min.X+t, y, c)
			setPixelSafe(dst, r.Max.X-1-t, y, c)
		}
	}
}

func setPixelSafe(dst *image.RGBA, x, y int, c color.RGBA) {
	if image.Pt(x, y).In(dst.Bounds()) {
		dst.SetRGBA(x, y, c)
	}
}
