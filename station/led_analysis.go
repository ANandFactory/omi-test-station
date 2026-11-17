package station

import (
	"encoding/json"
	"fmt"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"math"
	"os"
	"path/filepath"
	"strings"
)

const (
	OmiBoardDiameterMM = 29
)

const LEDBrightnessThreshold = 30.0

type LEDAnalysis struct {
	Brightness float64 `json:"brightness"`
	DeltaR     int     `json:"delta_r"`
	DeltaG     int     `json:"delta_g"`
	DeltaB     int     `json:"delta_b"`
	Dominant   string  `json:"dominant"`
	PeakX      int     `json:"peak_x"`
	PeakY      int     `json:"peak_y"`
}

func (a LEDAnalysis) IsLEDOn() bool {
	return a.Brightness >= LEDBrightnessThreshold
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

	// Use center deltas when the peak is not saturated (clear color signal).
	// Only fall back to glow ring (20-50px out) when the center is clipped
	// white — all channels high and close together (camera saturation).
	centerDom := maxColorChannel(dr, dg, db)
	dominant := centerDom
	maxCh := maxAbs(dr, dg, db)
	minCh := minPos(dr, dg, db)
	if maxCh > 200 && minCh > 0 && float64(minCh)/float64(maxCh) > 0.7 {
		ring := glowRingDominant(baseline, frame, peak.x, peak.y)
		if ring != "" {
			dominant = ring
		}
	}

	return LEDAnalysis{
		Brightness: brightness,
		DeltaR:     dr, DeltaG: dg, DeltaB: db,
		Dominant: dominant,
		PeakX:    peak.x, PeakY: peak.y,
	}
}

func AnnotateLEDCapture(frame image.Image, a LEDAnalysis, verdict string) *image.RGBA {
	b := frame.Bounds()
	dst := image.NewRGBA(b)
	draw.Draw(dst, b, frame, b.Min, draw.Src)

	cx, cy := a.PeakX, a.PeakY

	drawCircleOnImage(dst, cx, cy, 60, color.RGBA{255, 255, 0, 200}, 2)

	for i := -20; i <= 20; i++ {
		for t := -1; t <= 1; t++ {
			setPixelSafe(dst, cx+i, cy+t, color.RGBA{255, 0, 0, 255})
			setPixelSafe(dst, cx+t, cy+i, color.RGBA{255, 0, 0, 255})
		}
	}

	var verdictColor color.RGBA
	if strings.EqualFold(verdict, "PASS") {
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

type ledAnalyzeOutput struct {
	LEDAnalysis
	Verdict       string `json:"verdict"`
	AnnotatedPath string `json:"annotated_path,omitempty"`
}

func CmdLEDAnalyze(args []string) error {
	fs := pflag.NewFlagSet("led-analyze", pflag.ExitOnError)
	baselinePath := fs.String("baseline", "", "Baseline image (LED off)")
	framePath := fs.String("frame", "", "Frame image (LED on)")
	outputDir := fs.String("output-dir", ".", "Output directory for annotated image")
	expectedColor := fs.String("expected", "", "Expected dominant color: R, G, or B")
	boardCX := fs.Int("board-cx", 0, "Board center X (pixels)")
	boardCY := fs.Int("board-cy", 0, "Board center Y (pixels)")
	boardRadius := fs.Int("board-radius", 0, "Board radius (pixels)")
	fs.Parse(args)

	if *baselinePath == "" || *framePath == "" {
		return fmt.Errorf("usage: led-analyze --baseline <path> --frame <path>")
	}

	baseline, err := loadJPEGFile(*baselinePath)
	if err != nil {
		return fmt.Errorf("load baseline: %w", err)
	}
	frame, err := loadJPEGFile(*framePath)
	if err != nil {
		return fmt.Errorf("load frame: %w", err)
	}

	cx, cy, radius := *boardCX, *boardCY, *boardRadius

	// Read calibration from viper (config.yaml / env) if not passed via flags
	if cx == 0 && cy == 0 && radius == 0 {
		vcx := viper.GetInt("calibration.board_center_x")
		vcy := viper.GetInt("calibration.board_center_y")
		vr := viper.GetInt("calibration.board_radius_px")
		if vcx > 0 && vcy > 0 && vr > 0 {
			cx, cy, radius = vcx, vcy, vr
		}
	}

	var analysis LEDAnalysis
	if cx > 0 && cy > 0 && radius > 0 {
		roi := ledROI(cx, cy, radius)
		analysis = AnalyzeLEDFrameInBounds(baseline, frame, roi)
	} else {
		analysis = AnalyzeLEDFrame(baseline, frame)
	}

	verdict := "PASS"
	if analysis.Brightness < LEDBrightnessThreshold {
		verdict = "FAIL"
	} else if *expectedColor != "" && analysis.Dominant != strings.ToUpper(*expectedColor) {
		verdict = "FAIL"
	}

	annName := strings.TrimSuffix(filepath.Base(*framePath), ".jpg") + "_annotated.jpg"
	annPath := filepath.Join(*outputDir, annName)

	dst := AnnotateLEDCapture(frame, analysis, verdict)
	if cx > 0 && cy > 0 && radius > 0 {
		drawCircleOnImage(dst, cx, cy, radius, color.RGBA{0, 255, 0, 120}, 1)
	}
	if err := SaveAnnotatedJPEG(dst, annPath); err != nil {
		return fmt.Errorf("save annotated: %w", err)
	}

	out := ledAnalyzeOutput{
		LEDAnalysis:   analysis,
		Verdict:       verdict,
		AnnotatedPath: annPath,
	}
	j, _ := json.Marshal(out)
	fmt.Println(string(j))
	return nil
}

// ledROI computes the LED search zone from the board center.
// The LED is near the top of the board, roughly 0.3 radii from center.
// We search a box of 0.4*radius around that point.
func ledROI(cx, cy, radius int) image.Rectangle {
	halfSize := int(float64(radius) * 0.4)
	return image.Rect(cx-halfSize, cy-halfSize, cx+halfSize, cy+halfSize)
}

func CaptureAndDecode(cam Camera, path string) (image.Image, error) {
	if err := cam.CaptureToFile(path); err != nil {
		return nil, err
	}
	return loadJPEGFile(path)
}

func loadJPEGFile(path string) (image.Image, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return jpeg.Decode(f)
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

// glowRingDominant samples an annular ring 20-50px from the LED peak.
// At this distance, light has dispersed enough to show true color —
// unlike the saturated center where all channels clip to white.
func glowRingDominant(baseline, frame image.Image, px, py int) string {
	bounds := frame.Bounds()
	const innerR, outerR = 20, 50
	const angleStep = 5
	var dr, dg, db float64
	var count float64
	for r := innerR; r <= outerR; r += 5 {
		for angle := 0; angle < 360; angle += angleStep {
			rad := float64(angle) * math.Pi / 180
			x := int(float64(px) + float64(r)*math.Cos(rad))
			y := int(float64(py) + float64(r)*math.Sin(rad))
			if !image.Pt(x, y).In(bounds) {
				continue
			}
			br, bg, bb, _ := baseline.At(x, y).RGBA()
			fr, fg, fb, _ := frame.At(x, y).RGBA()
			dr += float64(fr>>8) - float64(br>>8)
			dg += float64(fg>>8) - float64(bg>>8)
			db += float64(fb>>8) - float64(bb>>8)
			count++
		}
	}
	if count == 0 {
		return ""
	}
	dr /= count
	dg /= count
	db /= count
	// Only trust the ring if there's meaningful signal (brightness > 20)
	ringBright := math.Sqrt(dr*dr + dg*dg + db*db)
	if ringBright < 20 {
		return ""
	}
	return maxColorChannel(int(dr), int(dg), int(db))
}

func maxAbs(a, b, c int) int {
	m := a
	if b > m {
		m = b
	}
	if c > m {
		m = c
	}
	return m
}

func minPos(a, b, c int) int {
	if a < 0 {
		a = 0
	}
	if b < 0 {
		b = 0
	}
	if c < 0 {
		c = 0
	}
	m := a
	if b < m {
		m = b
	}
	if c < m {
		m = c
	}
	return m
}

func maxColorChannel(dr, dg, db int) string {
	// LED color = channel with largest positive delta (light added).
	// Negative deltas mean the channel got darker — not the LED color.
	if dr > 0 || dg > 0 || db > 0 {
		pr, pg, pb := dr, dg, db
		if pr < 0 {
			pr = 0
		}
		if pg < 0 {
			pg = 0
		}
		if pb < 0 {
			pb = 0
		}
		if pb >= pr && pb >= pg {
			return "B"
		}
		if pg >= pr && pg >= pb {
			return "G"
		}
		return "R"
	}
	// All negative — pick least negative as dominant
	if dr >= dg && dr >= db {
		return "R"
	}
	if dg >= dr && dg >= db {
		return "G"
	}
	return "B"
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

	// Gaussian-weighted average: center pixels (LED hotspot) dominate,
	// edge pixels (glow with green spillover) contribute less.
	const neighborhood = 12
	sigma := float64(neighborhood) / 2.5
	var bsR, bsG, bsB, fsR, fsG, fsB float64
	var wSum float64
	for y := bestY - neighborhood; y <= bestY+neighborhood; y++ {
		for x := bestX - neighborhood; x <= bestX+neighborhood; x++ {
			if x < imgBounds.Min.X || x >= imgBounds.Max.X || y < imgBounds.Min.Y || y >= imgBounds.Max.Y {
				continue
			}
			dx := float64(x - bestX)
			dy := float64(y - bestY)
			w := math.Exp(-(dx*dx + dy*dy) / (2 * sigma * sigma))
			br, bg, bb, _ := baseline.At(x, y).RGBA()
			bsR += w * float64(br>>8)
			bsG += w * float64(bg>>8)
			bsB += w * float64(bb>>8)
			fr, fg, fb, _ := frame.At(x, y).RGBA()
			fsR += w * float64(fr>>8)
			fsG += w * float64(fg>>8)
			fsB += w * float64(fb>>8)
			wSum += w
		}
	}
	if wSum == 0 {
		return ledPeak{x: bestX, y: bestY}
	}
	return ledPeak{
		x: bestX, y: bestY,
		baseR: uint8(bsR / wSum), baseG: uint8(bsG / wSum), baseB: uint8(bsB / wSum),
		frameR: uint8(fsR / wSum), frameG: uint8(fsG / wSum), frameB: uint8(fsB / wSum),
	}
}
