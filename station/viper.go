package station

import (
	"fmt"
	"os"
	"strings"

	"github.com/spf13/pflag"
	"github.com/spf13/viper"
	"go.yaml.in/yaml/v3"
)

// StationYAML is the unified config struct for station.yaml.
// Priority: defaults < station.yaml < OMI_* env vars < CLI flags.
type StationYAML struct {
	Station     StationSection     `mapstructure:"station"     yaml:"station"`
	Instruments InstrumentsSection `mapstructure:"instruments" yaml:"instruments"`
	Calibration CalibrationSection `mapstructure:"calibration" yaml:"calibration"`
	Run         RunSection         `mapstructure:"run"         yaml:"run"`
}

type StationSection struct {
	ID       string `mapstructure:"id"       yaml:"id"`
	Location string `mapstructure:"location" yaml:"location"`
	Operator string `mapstructure:"operator" yaml:"operator"`
}

type InstrumentsSection struct {
	Programmer string      `mapstructure:"programmer" yaml:"programmer,omitempty"`
	BLE        string      `mapstructure:"ble"        yaml:"ble,omitempty"`
	Camera     string      `mapstructure:"camera"     yaml:"camera,omitempty"`
	Speaker    string      `mapstructure:"speaker"    yaml:"speaker,omitempty"`
	Phone      string      `mapstructure:"phone"      yaml:"phone,omitempty"`
	UART       UARTSection `mapstructure:"uart"       yaml:"uart,omitempty"`
}

type UARTSection struct {
	Baud int `mapstructure:"baud" yaml:"baud,omitempty"`
}

type CalibrationSection struct {
	BoardCenterX   int     `mapstructure:"board_center_x"  yaml:"board_center_x,omitempty"`
	BoardCenterY   int     `mapstructure:"board_center_y"  yaml:"board_center_y,omitempty"`
	BoardRadiusPx  int     `mapstructure:"board_radius_px" yaml:"board_radius_px,omitempty"`
	CameraCrop     int     `mapstructure:"camera_crop"     yaml:"camera_crop,omitempty"`
	ScaleMMPerPx   float64 `mapstructure:"scale_mm_per_px" yaml:"scale_mm_per_px,omitempty"`
	CannyThreshold int     `mapstructure:"canny_threshold" yaml:"canny_threshold,omitempty"`
	AccumThreshold int     `mapstructure:"accum_threshold" yaml:"accum_threshold,omitempty"`
}

type RunSection struct {
	Timeout        int    `mapstructure:"timeout"          yaml:"timeout,omitempty"`
	Output         string `mapstructure:"output"           yaml:"output,omitempty"`
	DutID          string `mapstructure:"dut_id"           yaml:"dut_id,omitempty"`
	Board          string `mapstructure:"board"            yaml:"board,omitempty"`
	NoFlash        bool   `mapstructure:"no_flash"         yaml:"no_flash,omitempty"`
	NoUpload       bool   `mapstructure:"no_upload"        yaml:"no_upload,omitempty"`
	NoEncrypt      bool   `mapstructure:"no_encrypt"       yaml:"no_encrypt,omitempty"`
	PreserveUICR   bool   `mapstructure:"preserve_uicr"    yaml:"preserve_uicr,omitempty"`
	ContinueOnFail bool   `mapstructure:"continue_on_fail" yaml:"continue_on_fail,omitempty"`
	Verbose        bool   `mapstructure:"verbose"          yaml:"verbose,omitempty"`
	ServerURL      string `mapstructure:"server"           yaml:"server,omitempty"`
	FWVersion      string `mapstructure:"fw_version"       yaml:"fw_version,omitempty"`
}

var viperInitialized bool

func InitViper() {
	if viperInitialized {
		return
	}
	viperInitialized = true

	// 1. Defaults (lowest priority)
	viper.SetDefault("run.timeout", 120)
	viper.SetDefault("run.output", "runs")
	viper.SetDefault("run.dut_id", "DUT001")
	viper.SetDefault("run.board", "Omi CV1")
	viper.SetDefault("run.verbose", true)
	viper.SetDefault("instruments.uart.baud", 230400)

	// 2. Config file (station.yaml in CWD)
	if _, err := os.Stat("station.yaml"); err == nil {
		viper.SetConfigFile("station.yaml")
		if err := viper.ReadInConfig(); err != nil {
			fmt.Fprintf(os.Stderr, "WARNING: config file error: %v\n", err)
		}
	} else if _, err := os.Stat("station.yml"); err == nil {
		viper.SetConfigFile("station.yml")
		if err := viper.ReadInConfig(); err != nil {
			fmt.Fprintf(os.Stderr, "WARNING: config file error: %v\n", err)
		}
	}

	// 3. Environment variables (higher priority than config file)
	viper.SetEnvPrefix("OMI")
	viper.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	viper.AutomaticEnv()

	// Explicit bindings for keys where the auto-mapped env name differs
	viper.BindEnv("station.id", "OMI_STATION_ID")
	viper.BindEnv("station.location", "OMI_STATION_LOCATION")
	viper.BindEnv("station.operator", "OMI_OPERATOR")
	viper.BindEnv("instruments.programmer", "OMI_PROGRAMMER")
	viper.BindEnv("instruments.ble", "OMI_BLE")
	viper.BindEnv("instruments.camera", "OMI_CAMERA")
	viper.BindEnv("instruments.speaker", "OMI_SPEAKER")
	viper.BindEnv("instruments.phone", "OMI_PHONE")
	viper.BindEnv("instruments.uart.baud", "OMI_UART_BAUD")
	viper.BindEnv("calibration.camera_crop", "OMI_CAMERA_CROP")
	viper.BindEnv("run.timeout", "OMI_TIMEOUT")
	viper.BindEnv("run.dut_id", "OMI_DUT_ID")
	viper.BindEnv("run.output", "OMI_OUTPUT")
	viper.BindEnv("run.no_flash", "OMI_NO_FLASH")
	viper.BindEnv("run.no_upload", "OMI_NO_UPLOAD")
	viper.BindEnv("run.no_encrypt", "OMI_NO_ENCRYPT")
	viper.BindEnv("run.verbose", "OMI_VERBOSE")
}

// ConfigToRunContext builds a RunContext from the resolved viper state.
func ConfigToRunContext(fs *pflag.FlagSet) *RunContext {
	viper.BindPFlags(fs)

	var cfg StationYAML
	viper.Unmarshal(&cfg)

	// Apply --phone shorthand: if Phone serial is set, treat as android instruments
	if cfg.Instruments.Phone != "" {
		if cfg.Instruments.BLE == "" {
			viper.Set("instruments.ble", "android:http")
			cfg.Instruments.BLE = "android:http"
		}
		if cfg.Instruments.Speaker == "" {
			viper.Set("instruments.speaker", "android:adb")
			cfg.Instruments.Speaker = "android:adb"
		}
		if cfg.Instruments.Camera == "" {
			viper.Set("instruments.camera", "android:http")
			cfg.Instruments.Camera = "android:http"
		}
	}

	ctx := &RunContext{
		Baud:           cfg.Instruments.UART.Baud,
		Timeout:        cfg.Run.Timeout,
		DutID:          cfg.Run.DutID,
		Board:          cfg.Run.Board,
		OutputDir:      cfg.Run.Output,
		NoFlash:        cfg.Run.NoFlash,
		NoUpload:       cfg.Run.NoUpload,
		NoEncrypt:      cfg.Run.NoEncrypt,
		PreserveUICR:   cfg.Run.PreserveUICR,
		ContinueOnFail: cfg.Run.ContinueOnFail,
		FWVersion:      cfg.Run.FWVersion,
		ServerURL:      cfg.Run.ServerURL,
		Verbose:        cfg.Run.Verbose,
		Meta:           map[string]string{},
	}

	// Station identity: config fills in empty ldflags
	if cfg.Station.ID != "" && StationID == "" {
		StationID = cfg.Station.ID
	}
	if cfg.Station.Location != "" && StationLocation == "" {
		StationLocation = cfg.Station.Location
	}
	if cfg.Station.Operator != "" && StationOperator == "" {
		StationOperator = cfg.Station.Operator
	}

	ctx.Instruments, ctx.VisionCalibration = buildInstrumentsFromConfig(cfg)

	return ctx
}

func buildInstrumentsFromConfig(cfg StationYAML) (*InstrumentSet, *VisionCalibration) {
	flags := InstrumentFlags{
		Programmer: ParseInstrumentSpec(cfg.Instruments.Programmer),
		BLE:        ParseInstrumentSpec(cfg.Instruments.BLE),
		Speaker:    ParseInstrumentSpec(cfg.Instruments.Speaker),
		Camera:     ParseInstrumentSpec(cfg.Instruments.Camera),
	}

	if cfg.Instruments.Phone != "" {
		flags.Phone = true
	}
	flags.ApplyPhoneShorthand()

	detected := DetectAllInstruments()
	flags.AutoDetect(detected)

	set, err := flags.BuildInstrumentSet(cfg.Instruments.UART.Baud)
	if err != nil {
		fmt.Fprintf(os.Stderr, "instruments: %v\n", err)
		os.Exit(1)
	}

	var vc *VisionCalibration
	if cfg.Calibration.BoardCenterX > 0 || cfg.Calibration.CameraCrop > 0 {
		vc = &VisionCalibration{
			BoardCenterX:   cfg.Calibration.BoardCenterX,
			BoardCenterY:   cfg.Calibration.BoardCenterY,
			BoardRadiusPx:  cfg.Calibration.BoardRadiusPx,
			ScaleMMPerPx:   cfg.Calibration.ScaleMMPerPx,
			CameraCrop:     cfg.Calibration.CameraCrop,
			CannyThreshold: cfg.Calibration.CannyThreshold,
			AccumThreshold: cfg.Calibration.AccumThreshold,
		}
		if cam, ok := set.Camera.(*AndroidCamera); ok && vc.CameraCrop > 0 {
			cam.CropPercent = vc.CameraCrop
		}
	}

	return set, vc
}

// SaveConfigYAML writes a StationYAML to a YAML file.
func SaveConfigYAML(path string, cfg StationYAML) error {
	data, err := yaml.Marshal(cfg)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0644)
}

// LoadConfigYAML reads a StationYAML from a YAML file.
func LoadConfigYAML(path string) (StationYAML, error) {
	var cfg StationYAML
	data, err := os.ReadFile(path)
	if err != nil {
		return cfg, err
	}
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return cfg, err
	}
	return cfg, nil
}

// CalibrationToVision converts a CalibrationSection to VisionCalibration.
func CalibrationToVision(c CalibrationSection) *VisionCalibration {
	if c.BoardCenterX == 0 && c.CameraCrop == 0 {
		return nil
	}
	return &VisionCalibration{
		BoardCenterX:   c.BoardCenterX,
		BoardCenterY:   c.BoardCenterY,
		BoardRadiusPx:  c.BoardRadiusPx,
		ScaleMMPerPx:   c.ScaleMMPerPx,
		CameraCrop:     c.CameraCrop,
		CannyThreshold: c.CannyThreshold,
		AccumThreshold: c.AccumThreshold,
	}
}
