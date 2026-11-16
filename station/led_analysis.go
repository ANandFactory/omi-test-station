package station

import (
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"os"
)

const (
	OmiBoardDiameterMM = 29
)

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
