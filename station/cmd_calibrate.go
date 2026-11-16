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

func OpenCVInstallGuide() string {
	return `This binary does not include OpenCV support.
The 'calibrate' command requires a build with OpenCV enabled.

Contact your build provider for a binary built with GOCV=1,
or install OpenCV and rebuild from source:

  macOS:   brew install opencv@4
  Ubuntu:  sudo apt install libopencv-dev
  Build:   make local-build PHASE=<phase> GOCV=1`
}

func CmdCalibrate(args []string) error {
	fs := flag.NewFlagSet("calibrate", flag.ExitOnError)
	camera := fs.String("camera", "", "Camera instrument (android:http, mac:<device>)")
	phone := fs.String("phone", "", "Phone serial (shorthand for --camera android:http)")
	stationCfg := fs.String("station-config", "", "Station config JSON (loads camera + calibration)")
	save := fs.String("save", "", "Save calibration to this station.json")
	reset := fs.Bool("reset", false, "Ignore saved calibration, re-tune from scratch")
	fs.Parse(args)

	// Load station config if provided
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

	// Open camera
	cam := resolveCalibrateCamera(*camera, *phone)
	if cam == nil {
		return fmt.Errorf("no camera available — use --camera or --phone")
	}
	fmt.Printf("Opening %s ...\n", cam.Name())
	if err := cam.Open(context.Background()); err != nil {
		return fmt.Errorf("camera open: %w", err)
	}
	defer cam.Close()

	// Capture
	capturePath := filepath.Join(".", fmt.Sprintf("align_%s.jpg", time.Now().Format("20060102-150405")))
	fmt.Printf("Capturing ...\n")
	if _, err := CaptureAndDecode(cam, capturePath); err != nil {
		return fmt.Errorf("capture: %w", err)
	}

	// Detect board
	fmt.Printf("Detecting board ...\n")
	ext := filepath.Ext(capturePath)
	base := capturePath[:len(capturePath)-len(ext)]
	annotatedPath := base + "_annotated" + ext

	if !HasOpenCV() {
		fmt.Printf("\n%s\n", OpenCVInstallGuide())
		return fmt.Errorf("OpenCV not available")
	}

	det, err := DetectBoardAnnotatedWithCalibration(capturePath, annotatedPath, cal)
	if err != nil {
		fmt.Printf("\n  FAIL  board not detected: %v\n", err)
		fmt.Printf("  Check: camera sees the board, silver ring is visible, lighting is even\n")
		return err
	}

	// Alignment report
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
	fmt.Printf("  Params: canny=%d accum=%d (%s)\n",
		det.Params.CannyThreshold, det.Params.AccumThreshold, usedCal)
	fmt.Printf("  Image: %s\n", annotatedPath)

	if det.Confidence < 0.4 {
		fmt.Println("\n  FAIL — reposition camera and retry")
		return fmt.Errorf("low confidence: %.0f%%", det.Confidence*100)
	}
	if det.Confidence < 0.7 {
		fmt.Println("\n  WARN — low confidence, check lighting and alignment")
	} else {
		fmt.Println("\n  PASS")
	}

	// Print calibration
	newCal := det.ToCalibration(30)
	calJSON, _ := json.MarshalIndent(newCal, "  ", "  ")
	fmt.Printf("\n  Calibration:\n  %s\n", string(calJSON))

	// Save if requested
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
