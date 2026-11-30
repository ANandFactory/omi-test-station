package station

// VisionCalibration holds camera-based board detection parameters.
type VisionCalibration struct {
	CannyThreshold int     `json:"canny_threshold" yaml:"canny_threshold"`
	AccumThreshold int     `json:"accum_threshold" yaml:"accum_threshold"`
	BoardCenterX   int     `json:"board_center_x"  yaml:"board_center_x"`
	BoardCenterY   int     `json:"board_center_y"  yaml:"board_center_y"`
	BoardRadiusPx  int     `json:"board_radius_px" yaml:"board_radius_px"`
	ScaleMMPerPx   float64 `json:"scale_mm_per_px" yaml:"scale_mm_per_px"`
	CameraCrop     int     `json:"camera_crop"     yaml:"camera_crop"`
}
