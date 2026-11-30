package station

import (
	anf "anandfactory/sdk"
	"context"
	"encoding/json"
	"fmt"
	"github.com/spf13/pflag"
	"image"
	"image/color"
	"image/draw"
	_ "image/jpeg"
	"math"
	"path/filepath"
	"strings"
	"time"
)

func CmdCalibrate(args []string) error {
	fs := pflag.NewFlagSet("calibrate", pflag.ExitOnError)
	camera := fs.String("camera", "", "Camera instrument (android:http, mac:<device>)")
	phone := fs.String("phone", "", "Phone serial (shorthand for --camera android:http)")
	defaultSave := ""
	if p, err := UserConfigPath(); err == nil {
		defaultSave = p
	}
	save := fs.String("save", defaultSave, "Save calibration to config file")
	fs.Parse(args)

	var existingYAML *StationYAML
	if *save != "" {
		if cfg, err := LoadConfigYAML(*save); err == nil {
			existingYAML = &cfg
		}
	}

	cam := resolveCalibrateCamera(*camera, *phone)
	if cam == nil {
		return fmt.Errorf("no camera available — use --camera or --phone")
	}
	fmt.Printf("Opening %s ...\n", cam.Name())
	if err := cam.Open(context.Background()); err != nil {
		return fmt.Errorf("camera open: %w", err)
	}
	defer cam.Close()

	cropSteps := []int{70, 50, 30}
	andCam, canZoom := cam.(*AndroidCamera)

	type attempt struct {
		crop       int
		path       string
		det        *BoardDetection
		confidence float64
	}

	var best *attempt
	for _, crop := range cropSteps {
		if canZoom {
			andCam.CropPercent = crop
		}
		label := "full"
		if crop > 0 {
			label = fmt.Sprintf("%d%%", crop)
		}
		capPath := filepath.Join(".", fmt.Sprintf("align_%s_crop%d.jpg", time.Now().Format("20060102-150405"), crop))
		fmt.Printf("\n  [%s] Capturing ...\n", label)
		if _, err := CaptureAndDecode(cam, capPath); err != nil {
			fmt.Printf("  [%s] capture failed: %v\n", label, err)
			continue
		}
		fmt.Printf("  [%s] Detecting board ...\n", label)
		det, err := detectBoardViaAPI(capPath)
		if err != nil {
			fmt.Printf("  [%s] not detected: %v\n", label, err)
			continue
		}
		fmt.Printf("  [%s] confidence=%.0f%% center=(%.0f,%.0f) r=%.0f\n",
			label, det.Confidence*100, det.CenterX, det.CenterY, det.Radius)
		a := &attempt{crop: crop, path: capPath, det: det, confidence: det.Confidence}
		if best == nil || a.confidence > best.confidence+0.05 {
			best = a
		}
		if a.confidence >= 0.95 {
			fmt.Printf("  [%s] high confidence — using this crop level\n", label)
			break
		}
		if !canZoom {
			break
		}
	}

	if best == nil {
		fmt.Printf("\n  FAIL  board not detected at any crop level\n")
		fmt.Printf("  Check: camera sees the board, silver ring is visible, lighting is even\n")
		return fmt.Errorf("board not detected")
	}

	capturePath := best.path
	det := best.det
	bestCrop := best.crop
	if len(cropSteps) > 1 && canZoom {
		label := "full"
		if bestCrop > 0 {
			label = fmt.Sprintf("%d%%", bestCrop)
		}
		fmt.Printf("\n  Best crop: %s (confidence %.0f%%)\n", label, best.confidence*100)
	}

	offsetX := det.CenterX - float64(det.ImageW)/2
	offsetY := det.CenterY - float64(det.ImageH)/2
	offsetMM := math.Sqrt(offsetX*offsetX+offsetY*offsetY) * det.ScaleMM()

	centered := math.Abs(offsetX) <= 20 && math.Abs(offsetY) <= 20
	var dirs string
	if !centered {
		if offsetY > 20 {
			dirs += "UP "
		} else if offsetY < -20 {
			dirs += "DOWN "
		}
		if offsetX > 20 {
			dirs += "LEFT "
		} else if offsetX < -20 {
			dirs += "RIGHT "
		}
		dirs = strings.TrimSpace(dirs)
	}

	annPath := strings.TrimSuffix(capturePath, ".jpg") + "_annotated.jpg"
	annotated := annotateCalibrateCapture(capturePath, annPath, det, centered, dirs) == nil

	fmt.Printf("\n  Board:  (%.0f, %.0f) r=%.0fpx  %.1fmm diameter\n",
		det.CenterX, det.CenterY, det.Radius, det.DiameterPx()*det.ScaleMM())
	fmt.Printf("  Offset: %.0fpx (%.1fmm) from image center\n",
		math.Sqrt(offsetX*offsetX+offsetY*offsetY), offsetMM)

	if !centered {
		fmt.Printf("  Adjust: move camera %s (offset: %.0f, %.0f px)\n", dirs, offsetX, offsetY)
	} else {
		fmt.Printf("  Centered: within 20px tolerance\n")
	}

	fmt.Printf("  Confidence: %.0f%%\n", det.Confidence*100)

	fmt.Printf("  Params: canny=%d accum=%d (via platform API)\n",
		det.Params.CannyThreshold, det.Params.AccumThreshold)

	if det.Confidence < 0.4 {
		fmt.Println("\n  FAIL — reposition camera and retry")
		return fmt.Errorf("low confidence: %.0f%%", det.Confidence*100)
	}
	if det.Confidence < 0.7 {
		fmt.Println("\n  WARN — low confidence, check lighting and alignment")
	} else {
		fmt.Println("\n  PASS")
	}

	newCal := &VisionCalibration{
		CannyThreshold: det.Params.CannyThreshold,
		AccumThreshold: det.Params.AccumThreshold,
		BoardCenterX:   int(det.CenterX),
		BoardCenterY:   int(det.CenterY),
		BoardRadiusPx:  int(det.Radius),
		ScaleMMPerPx:   det.ScaleMM(),
		CameraCrop:     bestCrop,
	}
	calJSON, _ := json.MarshalIndent(newCal, "  ", "  ")
	fmt.Printf("\n  Calibration:\n  %s\n", string(calJSON))

	if *save != "" && det.Confidence >= 0.7 {
		newCalSection := CalibrationSection{
			BoardCenterX:   newCal.BoardCenterX,
			BoardCenterY:   newCal.BoardCenterY,
			BoardRadiusPx:  newCal.BoardRadiusPx,
			ScaleMMPerPx:   newCal.ScaleMMPerPx,
			CameraCrop:     newCal.CameraCrop,
			CannyThreshold: newCal.CannyThreshold,
			AccumThreshold: newCal.AccumThreshold,
		}

		ycfg := StationYAML{}
		if existingYAML != nil {
			ycfg = *existingYAML
		}
		ycfg.Calibration = newCalSection
		if err := SaveConfigYAML(*save, ycfg); err != nil {
			return fmt.Errorf("save config: %w", err)
		}
		fmt.Printf("\n  Saved to %s\n", *save)
	} else if *save != "" && det.Confidence < 0.7 {
		fmt.Println("\n  Not saved — confidence too low. Fix alignment and retry.")
	} else if *save == "" && det.Confidence >= 0.7 {
		fmt.Println("\n  To persist: re-run with --save <path>")
	}

	fmt.Println("\n  Output files:")
	fmt.Printf("    Raw capture:  %s\n", capturePath)
	if annotated {
		fmt.Printf("    Annotated:    %s\n", annPath)
	}

	return nil
}

func detectBoardViaAPI(imagePath string) (*BoardDetection, error) {
	c := Platform()
	if c == nil {
		return nil, fmt.Errorf("platform client not available — set ANF_TOKEN or build with platform mode")
	}

	providerID := ANFVisionProvider
	if providerID == "" {
		return nil, fmt.Errorf("vision provider not configured — set ANF_VISION_PROVIDER or rebuild")
	}
	programID := ANFProgramID
	stationID := StationID

	fmt.Printf("  Calling platform API...\n")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	result, err := c.Calibrate(ctx, providerID, programID, imagePath, &anf.CalibrateOptions{StationID: stationID})
	if err != nil {
		return nil, err
	}
	if len(result.Circles) == 0 {
		return nil, fmt.Errorf("no board detected by platform API")
	}

	cal := result.Calibration
	fmt.Printf("  API responded in %dms\n", result.LatencyMs)

	return &BoardDetection{
		CenterX:    cal.CenterX,
		CenterY:    cal.CenterY,
		Radius:     cal.BoardRadiusPx,
		Confidence: result.Circles[0].Confidence,
		ImageW:     cal.ImageW,
		ImageH:     cal.ImageH,
		Params: DetectParams{
			CannyThreshold: cal.CannyThreshold,
			AccumThreshold: cal.AccumThreshold,
		},
	}, nil
}

func annotateCalibrateCapture(rawPath, annPath string, det *BoardDetection, centered bool, dirs string) error {
	frame, err := loadJPEGFile(rawPath)
	if err != nil {
		return err
	}
	b := frame.Bounds()
	dst := image.NewRGBA(b)
	draw.Draw(dst, b, frame, b.Min, draw.Src)

	cx := int(det.CenterX)
	cy := int(det.CenterY)
	r := int(det.Radius)
	imgCX := b.Dx() / 2
	imgCY := b.Dy() / 2

	// Board circle (green)
	drawCircleOnImage(dst, cx, cy, r, color.RGBA{0, 255, 0, 200}, 3)

	// Board center crosshair (green)
	for i := -15; i <= 15; i++ {
		setPixelSafe(dst, cx+i, cy, color.RGBA{0, 255, 0, 255})
		setPixelSafe(dst, cx, cy+i, color.RGBA{0, 255, 0, 255})
	}

	// Image center crosshair (white)
	for i := -25; i <= 25; i++ {
		for t := -1; t <= 1; t++ {
			setPixelSafe(dst, imgCX+i, imgCY+t, color.RGBA{255, 255, 255, 200})
			setPixelSafe(dst, imgCX+t, imgCY+i, color.RGBA{255, 255, 255, 200})
		}
	}

	// Offset line from image center to board center (red if not centered, green if centered)
	lineColor := color.RGBA{255, 60, 60, 220}
	if centered {
		lineColor = color.RGBA{0, 200, 0, 220}
	}
	drawLine(dst, imgCX, imgCY, cx, cy, lineColor, 2)

	// Verdict bar at top
	barH := b.Dy() / 40
	if barH < 10 {
		barH = 10
	}
	barColor := color.RGBA{0, 180, 0, 220}
	if !centered {
		barColor = color.RGBA{220, 160, 0, 220}
	}
	if det.Confidence < 0.4 {
		barColor = color.RGBA{200, 0, 0, 220}
	}
	draw.Draw(dst, image.Rect(0, 0, b.Dx(), barH), &image.Uniform{barColor}, image.Point{}, draw.Over)

	return SaveAnnotatedJPEG(dst, annPath)
}

func drawLine(dst *image.RGBA, x0, y0, x1, y1 int, c color.RGBA, thickness int) {
	dx := math.Abs(float64(x1 - x0))
	dy := math.Abs(float64(y1 - y0))
	steps := int(math.Max(dx, dy))
	if steps == 0 {
		return
	}
	for i := 0; i <= steps; i++ {
		t := float64(i) / float64(steps)
		px := int(float64(x0) + t*float64(x1-x0))
		py := int(float64(y0) + t*float64(y1-y0))
		for tx := -thickness / 2; tx <= thickness/2; tx++ {
			for ty := -thickness / 2; ty <= thickness/2; ty++ {
				setPixelSafe(dst, px+tx, py+ty, c)
			}
		}
	}
}

func resolveCalibrateCamera(cameraFlag, phoneFlag string) Camera {
	if phoneFlag != "" {
		return NewAndroidCamera(phoneFlag)
	}
	if cameraFlag != "" {
		spec := ParseInstrumentSpec(cameraFlag)
		if spec.Backend == "android" {
			return NewAndroidCamera(spec.Address)
		}
		return NewMacCamera(spec.Address)
	}
	return NewAndroidCamera("")
}
