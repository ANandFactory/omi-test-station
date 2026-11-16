package station

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"os"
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

type calibrateAPIResponse struct {
	Circles []struct {
		X          float64 `json:"x"`
		Y          float64 `json:"y"`
		Radius     float64 `json:"radius"`
		Confidence float64 `json:"confidence"`
	} `json:"circles"`
	Calibration struct {
		CenterX        float64 `json:"center_x"`
		CenterY        float64 `json:"center_y"`
		BoardRadiusPx  float64 `json:"board_radius_px"`
		BoardDiamMM    int     `json:"board_diameter_mm"`
		ScaleMMPerPx   float64 `json:"scale_mm_per_px"`
		CannyThreshold int     `json:"canny_threshold"`
		AccumThreshold int     `json:"accum_threshold"`
		ImageW         int     `json:"image_w"`
		ImageH         int     `json:"image_h"`
	} `json:"calibration"`
	LatencyMs int    `json:"latency_ms"`
	Error     string `json:"error,omitempty"`
}

func detectBoardViaAPI(imagePath string) (*BoardDetection, error) {
	baseURL := EffectiveBaseURL()
	token := ANFToken
	if token == "" {
		token = os.Getenv("ANF_TOKEN")
	}
	if baseURL == "" || token == "" {
		return nil, fmt.Errorf("platform API requires ANF_BASE_URL and ANF_TOKEN (set via env or platform build)")
	}

	f, err := os.Open(imagePath)
	if err != nil {
		return nil, fmt.Errorf("open image: %w", err)
	}
	defer f.Close()

	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	part, err := w.CreateFormFile("file", filepath.Base(imagePath))
	if err != nil {
		return nil, fmt.Errorf("create form: %w", err)
	}
	if _, err := io.Copy(part, f); err != nil {
		return nil, fmt.Errorf("copy image: %w", err)
	}
	w.WriteField("station_id", StationID)
	w.WriteField("program_id", ANFProgramID)
	w.Close()

	url := baseURL + "/api/v1/calibrate"
	fmt.Printf("  POST %s (%d bytes)...\n", url, buf.Len())

	req, err := http.NewRequest("POST", url, &buf)
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Content-Type", w.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+token)

	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("API request failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("API returned %d: %s", resp.StatusCode, string(body))
	}

	var apiResp calibrateAPIResponse
	if err := json.Unmarshal(body, &apiResp); err != nil {
		return nil, fmt.Errorf("parse response: %w", err)
	}
	if apiResp.Error != "" {
		return nil, fmt.Errorf("API error: %s", apiResp.Error)
	}
	if len(apiResp.Circles) == 0 {
		return nil, fmt.Errorf("no board detected by platform API")
	}

	c := apiResp.Calibration
	fmt.Printf("  API responded in %dms\n", apiResp.LatencyMs)

	return &BoardDetection{
		CenterX:    c.CenterX,
		CenterY:    c.CenterY,
		Radius:     c.BoardRadiusPx,
		Confidence: apiResp.Circles[0].Confidence,
		ImageW:     c.ImageW,
		ImageH:     c.ImageH,
		Params: DetectParams{
			CannyThreshold: c.CannyThreshold,
			AccumThreshold: c.AccumThreshold,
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
