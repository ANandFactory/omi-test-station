package anandfactory

import (
	"context"
	"encoding/json"
	"fmt"
)

type CalibrateResult struct {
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

func (c *Client) Calibrate(ctx context.Context, providerID, programID, stationID, imagePath string) (*CalibrateResult, error) {
	fields := map[string]string{
		"provider_id": providerID,
		"program_id":  programID,
		"station_id":  stationID,
	}
	files := map[string]string{
		"file": imagePath,
	}
	data, err := c.uploadMultipart(ctx, "/ai/calibrate", files, fields)
	if err != nil {
		return nil, fmt.Errorf("calibrate: %w", err)
	}
	var result CalibrateResult
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, fmt.Errorf("calibrate: invalid response: %w", err)
	}
	if result.Error != "" {
		return nil, fmt.Errorf("calibrate: %s", result.Error)
	}
	return &result, nil
}

type TranscribeResult struct {
	Text      string `json:"text"`
	WordCount int    `json:"word_count,omitempty"`
}

type transcribeOpts struct {
	stationID string
	deviceID  string
}

type TranscribeOption func(*transcribeOpts)

func WithStationID(id string) TranscribeOption {
	return func(o *transcribeOpts) { o.stationID = id }
}

func WithDeviceID(id string) TranscribeOption {
	return func(o *transcribeOpts) { o.deviceID = id }
}

func (c *Client) Transcribe(ctx context.Context, providerID, programID, audioPath string, opts ...TranscribeOption) (*TranscribeResult, error) {
	o := transcribeOpts{}
	for _, fn := range opts {
		fn(&o)
	}
	fields := map[string]string{
		"provider_id": providerID,
		"program_id":  programID,
	}
	if o.stationID != "" {
		fields["station_id"] = o.stationID
	}
	if o.deviceID != "" {
		fields["device_id"] = o.deviceID
	}
	files := map[string]string{
		"file": audioPath,
	}
	data, err := c.uploadMultipart(ctx, "/services/transcribe", files, fields)
	if err != nil {
		return nil, fmt.Errorf("transcribe: %w", err)
	}
	var raw map[string]interface{}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("transcribe: invalid response: %w", err)
	}
	text, _ := raw["text"].(string)
	if text == "" {
		if segments, ok := raw["segments"].([]interface{}); ok {
			for _, seg := range segments {
				if m, ok := seg.(map[string]interface{}); ok {
					if t, ok := m["text"].(string); ok {
						text += t + " "
					}
				}
			}
		}
	}
	wc := 0
	if text != "" {
		for _, c := range text {
			if c == ' ' {
				wc++
			}
		}
		wc++
	}
	return &TranscribeResult{Text: text, WordCount: wc}, nil
}
