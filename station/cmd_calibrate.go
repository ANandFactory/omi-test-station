package station

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"path/filepath"
	"time"
)

func CmdCalibrate(args []string) error {
	fs := flag.NewFlagSet("calibrate", flag.ExitOnError)
	camera := fs.String("camera", "", "Camera instrument (android:http, mac:<device>)")
	phone := fs.String("phone", "", "Phone serial (shorthand for --camera android:http)")
	stationCfg := fs.String("station-config", "", "Station config JSON (loads camera + calibration)")
	save := fs.String("save", "", "Save calibration to this station.json")
	reset := fs.Bool("reset", false, "Ignore saved calibration, re-tune from scratch")
	local := fs.Bool("local", false, "Use local OpenCV instead of platform API (requires GOCV=1 build)")
	fs.Parse(args)

	var cal *VisionCalibration
	var existingCfg *StationConfig
	cfgPath := *stationCfg
	if *save != "" && cfgPath == "" {
		cfgPath = *save
	}
	if cfgPath != "" && !*reset {
		cfg, err := LoadStationConfig(cfgPath)
		if err == nil {
			existingCfg = &cfg
			cal = cfg.Instruments.Camera.Vision
			if cal != nil && cal.AccumThreshold > 0 {
				fmt.Printf("Loaded calibration from %s (canny=%d, accum=%d, radius=%dpx)\n",
					cfgPath, cal.CannyThreshold, cal.AccumThreshold, cal.BoardRadiusPx)
			} else {
				cal = nil
			}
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

	capturePath := filepath.Join(".", fmt.Sprintf("align_%s.jpg", time.Now().Format("20060102-150405")))
	fmt.Printf("Capturing ...\n")
	if _, err := CaptureAndDecode(cam, capturePath); err != nil {
		return fmt.Errorf("capture: %w", err)
	}

	fmt.Printf("Detecting board ...\n")
	ext := filepath.Ext(capturePath)
	base := capturePath[:len(capturePath)-len(ext)]
	annotatedPath := base + "_annotated" + ext

	var det *BoardDetection
	var err error

	if *local {
		if !HasOpenCV() {
			return fmt.Errorf("--local requires OpenCV build (GOCV=1)")
		}
		det, err = DetectBoardAnnotatedWithCalibration(capturePath, annotatedPath, cal)
	} else {
		det, err = detectBoardViaAPI(capturePath)
	}

	if err != nil {
		fmt.Printf("\n  FAIL  board not detected: %v\n", err)
		fmt.Printf("  Check: camera sees the board, silver ring is visible, lighting is even\n")
		return err
	}

	offsetX := det.CenterX - float64(det.ImageW)/2
	offsetY := det.CenterY - float64(det.ImageH)/2
	offsetMM := math.Sqrt(offsetX*offsetX+offsetY*offsetY) * det.ScaleMM()

	fmt.Printf("\n  Board:  (%.0f, %.0f) r=%.0fpx  %.1fmm diameter\n",
		det.CenterX, det.CenterY, det.Radius, det.DiameterPx()*det.ScaleMM())
	fmt.Printf("  Offset: %.0fpx (%.1fmm) from image center\n",
		math.Sqrt(offsetX*offsetX+offsetY*offsetY), offsetMM)

	if math.Abs(offsetX) > 20 || math.Abs(offsetY) > 20 {
		dirs := ""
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
		fmt.Printf("  Adjust: move camera %s(offset: %.0f, %.0f px)\n", dirs, offsetX, offsetY)
	} else {
		fmt.Printf("  Centered: within 20px tolerance\n")
	}

	fmt.Printf("  Confidence: %.0f%%\n", det.Confidence*100)

	usedCal := "auto-tuned"
	if cal != nil {
		usedCal = "from station config"
	}
	if !*local {
		usedCal = "via platform API"
	}
	fmt.Printf("  Params: canny=%d accum=%d (%s)\n",
		det.Params.CannyThreshold, det.Params.AccumThreshold, usedCal)
	if *local {
		fmt.Printf("  Image: %s\n", annotatedPath)
	}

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
		BoardRadiusPx:  int(det.Radius),
		ScaleMMPerPx:   det.ScaleMM(),
		CameraCrop:     30,
	}
	calJSON, _ := json.MarshalIndent(newCal, "  ", "  ")
	fmt.Printf("\n  Calibration:\n  %s\n", string(calJSON))

	if *save != "" && det.Confidence >= 0.7 {
		cfg := StationConfig{}
		if existingCfg != nil {
			cfg = *existingCfg
		}
		cfg.Instruments.Camera.Vision = newCal
		if err := SaveStationConfig(*save, cfg); err != nil {
			return fmt.Errorf("save station config: %w", err)
		}
		fmt.Printf("\n  Saved to %s\n", *save)
	} else if *save != "" && det.Confidence < 0.7 {
		fmt.Println("\n  Not saved — confidence too low. Fix alignment and retry.")
	} else if *save == "" && det.Confidence >= 0.7 {
		fmt.Println("\n  To persist: re-run with --save <station.json>")
	}

	return nil
}

func detectBoardViaAPI(imagePath string) (*BoardDetection, error) {
	c := Platform()
	if c == nil {
		return nil, fmt.Errorf("platform client not available — set ANF_TOKEN or build with platform mode")
	}

	stationID := StationID
	programID := ANFProgramID

	fmt.Printf("  Calling platform API...\n")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	result, err := c.Calibrate(ctx, stationID, programID, imagePath)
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
