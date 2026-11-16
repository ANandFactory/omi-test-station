//go:build !gocv

package station

import (
	"fmt"
	"image"
)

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
	return fmt.Sprintf("board at (%.0f,%.0f) r=%.0fpx confidence=%.0f%%",
		d.CenterX, d.CenterY, d.Radius, d.Confidence*100)
}

func (d BoardDetection) ToCalibration(cropPercent int) *VisionCalibration {
	return nil
}

var errNoGoCV = fmt.Errorf("board detection requires OpenCV (not installed in this build)")

func HasOpenCV() bool { return false }

func DetectBoard(imagePath string) (*BoardDetection, error) {
	return nil, errNoGoCV
}

func DetectBoardWithCalibration(imagePath string, cal *VisionCalibration) (*BoardDetection, error) {
	return nil, errNoGoCV
}

func DetectBoardAnnotated(imagePath, outputPath string) (*BoardDetection, error) {
	return nil, errNoGoCV
}

func DetectBoardAnnotatedWithCalibration(imagePath, outputPath string, cal *VisionCalibration) (*BoardDetection, error) {
	return nil, errNoGoCV
}
