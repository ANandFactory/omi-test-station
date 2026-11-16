//go:build gocv

package station

import (
	"fmt"
	"image"
	"image/color"
	"math"

	"gocv.io/x/gocv"
)

func HasOpenCV() bool { return true }

type BoardDetection struct {
	CenterX    float64
	CenterY    float64
	Radius     float64
	Confidence float64
	ImageW     int
	ImageH     int
	Params     DetectParams
}

type DetectParams struct {
	CannyThreshold int `json:"canny_threshold"`
	AccumThreshold int `json:"accum_threshold"`
}

func (d BoardDetection) DiameterPx() float64 { return d.Radius * 2 }

func (d BoardDetection) ScaleMM() float64 {
	if d.Radius <= 0 {
		return 0
	}
	return float64(OmiBoardDiameterMM) / d.DiameterPx()
}

func (d BoardDetection) ROI(marginRatio float64) image.Rectangle {
	m := d.Radius * marginRatio
	return image.Rect(
		max(0, int(d.CenterX-m)),
		max(0, int(d.CenterY-m)),
		min(d.ImageW, int(d.CenterX+m)),
		min(d.ImageH, int(d.CenterY+m)),
	)
}

func (d BoardDetection) String() string {
	return fmt.Sprintf("board at (%.0f,%.0f) r=%.0fpx diam=%.1fmm confidence=%.0f%%",
		d.CenterX, d.CenterY, d.Radius,
		d.DiameterPx()*d.ScaleMM(), d.Confidence*100)
}

func (d BoardDetection) ToCalibration(cropPercent int) *VisionCalibration {
	return &VisionCalibration{
		CannyThreshold: d.Params.CannyThreshold,
		AccumThreshold: d.Params.AccumThreshold,
		BoardRadiusPx:  int(d.Radius),
		ScaleMMPerPx:   d.ScaleMM(),
		CameraCrop:     cropPercent,
	}
}

func DetectBoard(imagePath string) (*BoardDetection, error) {
	return DetectBoardWithCalibration(imagePath, nil)
}

func DetectBoardWithCalibration(imagePath string, cal *VisionCalibration) (*BoardDetection, error) {
	mat := gocv.IMRead(imagePath, gocv.IMReadColor)
	if mat.Empty() {
		return nil, fmt.Errorf("failed to read image: %s", imagePath)
	}
	defer mat.Close()

	if cal != nil && cal.CannyThreshold > 0 && cal.AccumThreshold > 0 {
		return detectWithParams(mat, cal.CannyThreshold, cal.AccumThreshold)
	}
	return autoTuneDetect(mat)
}

func autoTuneDetect(mat gocv.Mat) (*BoardDetection, error) {
	type attempt struct {
		canny, accum int
	}
	schedule := []attempt{
		{120, 80},
		{100, 60},
		{100, 40},
		{80, 30},
		{60, 20},
	}

	var best *BoardDetection
	for _, a := range schedule {
		det, err := detectWithParams(mat, a.canny, a.accum)
		if err != nil {
			continue
		}
		if best == nil || det.Confidence > best.Confidence {
			best = det
		}
		if best.Confidence >= 0.8 {
			break
		}
	}

	if best == nil {
		return nil, fmt.Errorf("no circular board detected (tried %d parameter sets)", len(schedule))
	}
	return best, nil
}

func detectWithParams(mat gocv.Mat, cannyThresh, accumThresh int) (*BoardDetection, error) {
	gray := gocv.NewMat()
	defer gray.Close()
	gocv.CvtColor(mat, &gray, gocv.ColorBGRToGray)

	blurred := gocv.NewMat()
	defer blurred.Close()
	gocv.MedianBlur(gray, &blurred, 5)

	imgW := mat.Cols()
	imgH := mat.Rows()
	minDim := imgW
	if imgH < minDim {
		minDim = imgH
	}

	circles := gocv.NewMat()
	defer circles.Close()
	gocv.HoughCirclesWithParams(blurred, &circles, gocv.HoughGradient,
		1,
		100,
		float64(cannyThresh),
		float64(accumThresh),
		minDim/20,
		minDim/2,
	)

	if circles.Empty() || circles.Cols() == 0 {
		return nil, fmt.Errorf("no circle at canny=%d accum=%d", cannyThresh, accumThresh)
	}

	cx := float64(circles.GetFloatAt(0, 0))
	cy := float64(circles.GetFloatAt(0, 1))
	radius := float64(circles.GetFloatAt(0, 2))

	confidence := computeConfidence(mat, cx, cy, radius, imgW, imgH)

	return &BoardDetection{
		CenterX:    cx,
		CenterY:    cy,
		Radius:     radius,
		Confidence: confidence,
		ImageW:     imgW,
		ImageH:     imgH,
		Params:     DetectParams{CannyThreshold: cannyThresh, AccumThreshold: accumThresh},
	}, nil
}

func computeConfidence(mat gocv.Mat, cx, cy, radius float64, imgW, imgH int) float64 {
	score := 1.0

	centerDist := math.Sqrt(math.Pow(cx-float64(imgW)/2, 2) + math.Pow(cy-float64(imgH)/2, 2))
	maxExpected := float64(imgW) * 0.4
	if centerDist > maxExpected {
		score *= 0.6
	} else if centerDist > float64(imgW)*0.25 {
		score *= 0.8
	}

	diamPx := radius * 2
	if diamPx < float64(imgW)*0.10 || diamPx > float64(imgW)*0.80 {
		score *= 0.5
	}

	gray := gocv.NewMat()
	defer gray.Close()
	gocv.CvtColor(mat, &gray, gocv.ColorBGRToGray)
	edges := gocv.NewMat()
	defer edges.Close()
	gocv.Canny(gray, &edges, 50, 150)

	ringInner := radius - 20
	ringOuter := radius + 20
	if ringInner < 0 {
		ringInner = 0
	}
	var ringEdges, ringTotal int
	for deg := 0.0; deg < 360; deg += 2.0 {
		rad := deg * math.Pi / 180
		for r := ringInner; r <= ringOuter; r += 2 {
			px := int(cx + r*math.Cos(rad))
			py := int(cy + r*math.Sin(rad))
			if px >= 0 && px < imgW && py >= 0 && py < imgH {
				ringTotal++
				if edges.GetUCharAt(py, px) > 0 {
					ringEdges++
				}
			}
		}
	}

	if ringTotal > 0 {
		edgeRatio := float64(ringEdges) / float64(ringTotal)
		circularity := math.Min(edgeRatio/0.2, 1.0)
		score *= circularity
	}

	return math.Max(0, math.Min(1, score))
}

func DetectBoardAnnotated(imagePath, outputPath string) (*BoardDetection, error) {
	return DetectBoardAnnotatedWithCalibration(imagePath, outputPath, nil)
}

func DetectBoardAnnotatedWithCalibration(imagePath, outputPath string, cal *VisionCalibration) (*BoardDetection, error) {
	mat := gocv.IMRead(imagePath, gocv.IMReadColor)
	if mat.Empty() {
		return nil, fmt.Errorf("failed to read image: %s", imagePath)
	}
	defer mat.Close()

	var det *BoardDetection
	var err error
	if cal != nil && cal.CannyThreshold > 0 && cal.AccumThreshold > 0 {
		det, err = detectWithParams(mat, cal.CannyThreshold, cal.AccumThreshold)
	} else {
		det, err = autoTuneDetect(mat)
	}
	if err != nil {
		return nil, err
	}

	green := color.RGBA{0, 255, 0, 255}
	yellow := color.RGBA{255, 255, 0, 255}
	red := color.RGBA{255, 0, 0, 255}
	white := color.RGBA{255, 255, 255, 255}

	center := image.Pt(int(det.CenterX), int(det.CenterY))
	gocv.Circle(&mat, center, int(det.Radius), green, 2)

	roi := det.ROI(1.2)
	gocv.Rectangle(&mat, roi, yellow, 2)

	gocv.Line(&mat, image.Pt(center.X-20, center.Y), image.Pt(center.X+20, center.Y), green, 2)
	gocv.Line(&mat, image.Pt(center.X, center.Y-20), image.Pt(center.X, center.Y+20), green, 2)

	imgCenter := image.Pt(det.ImageW/2, det.ImageH/2)
	gocv.Line(&mat, image.Pt(imgCenter.X-15, imgCenter.Y), image.Pt(imgCenter.X+15, imgCenter.Y), red, 2)
	gocv.Line(&mat, image.Pt(imgCenter.X, imgCenter.Y-15), image.Pt(imgCenter.X, imgCenter.Y+15), red, 2)

	label := fmt.Sprintf("r=%.0fpx conf=%.0f%%", det.Radius, det.Confidence*100)
	gocv.PutText(&mat, label, image.Pt(20, 40), gocv.FontHersheyPlain, 2, green, 2)

	params := fmt.Sprintf("canny=%d accum=%d", det.Params.CannyThreshold, det.Params.AccumThreshold)
	gocv.PutText(&mat, params, image.Pt(20, 70), gocv.FontHersheyPlain, 1.5, white, 1)

	gocv.IMWrite(outputPath, mat)
	return det, nil
}
