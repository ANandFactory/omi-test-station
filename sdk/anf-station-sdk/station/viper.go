package station

import (
	_ "embed"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/pflag"
	"github.com/spf13/viper"
	"go.yaml.in/yaml/v3"
)

type StationYAML struct {
	Station     StationSection          `mapstructure:"station"     yaml:"station"`
	Instruments InstrumentsSection      `mapstructure:"instruments" yaml:"instruments"`
	Calibration CalibrationSection      `mapstructure:"calibration" yaml:"calibration"`
	Programs    map[string]ProgramEntry `mapstructure:"programs"    yaml:"programs,omitempty"`
	Meta        map[string]string       `mapstructure:"meta"        yaml:"meta,omitempty"`
}

type StationSection struct {
	Name            string `mapstructure:"name"              yaml:"name"`
	ID              string `mapstructure:"id"                yaml:"id,omitempty"`
	Location        string `mapstructure:"location"          yaml:"location"`
	Operator        string `mapstructure:"operator"          yaml:"operator"`
	BoardRevision   string `mapstructure:"board_revision"    yaml:"board_revision,omitempty"`
	Token           string `mapstructure:"token"             yaml:"token,omitempty"`
	ProductID       string `mapstructure:"product_id"        yaml:"product_id,omitempty"`
	RevisionID      string `mapstructure:"revision_id"       yaml:"revision_id,omitempty"`
	STTServiceID    string `mapstructure:"stt_service_id"    yaml:"stt_service_id,omitempty"`
	VisionServiceID string `mapstructure:"vision_service_id" yaml:"vision_service_id,omitempty"`
}

type InstrumentsSection struct {
	Programmer string `mapstructure:"programmer" yaml:"programmer,omitempty"`
	BLE        string `mapstructure:"ble"        yaml:"ble,omitempty"`
	Camera     string `mapstructure:"camera"     yaml:"camera,omitempty"`
	Speaker    string `mapstructure:"speaker"    yaml:"speaker,omitempty"`
	Phone      string `mapstructure:"phone"      yaml:"phone,omitempty"`
	Power      string `mapstructure:"power"      yaml:"power,omitempty"`
	UART       string `mapstructure:"uart"       yaml:"uart,omitempty"`
	Baud       int    `mapstructure:"baud"       yaml:"baud,omitempty"`
}

type ProgramEntry struct {
	ID      string `mapstructure:"id"      yaml:"id"`
	Version string `mapstructure:"version" yaml:"version"`
}

// PlatformSection holds build-time-only platform values (ldflags/env, not in config.yaml).
type PlatformSection struct {
	Mode      string `mapstructure:"mode"       yaml:"mode,omitempty"`
	BaseURL   string `mapstructure:"base_url"   yaml:"base_url,omitempty"`
	ProgramID string `mapstructure:"program_id" yaml:"program_id,omitempty"`
	PublicKey string `mapstructure:"public_key"  yaml:"public_key,omitempty"`
}

// BuildSection holds build-time-only metadata (ldflags, not in config.yaml).
type BuildSection struct {
	GitSHA           string `mapstructure:"git_sha"            yaml:"git_sha,omitempty"`
	AppHash          string `mapstructure:"app_hash"           yaml:"app_hash,omitempty"`
	NetHash          string `mapstructure:"net_hash"           yaml:"net_hash,omitempty"`
	Version          string `mapstructure:"version"            yaml:"version,omitempty"`
	CompanionVersion string `mapstructure:"companion_version"  yaml:"companion_version,omitempty"`
}

// RunSection holds runtime defaults (viper defaults + CLI flags, not in config.yaml).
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
	PreserveState  bool   `mapstructure:"preserve_uicr"    yaml:"preserve_uicr,omitempty"`
	ContinueOnFail bool   `mapstructure:"continue_on_fail" yaml:"continue_on_fail,omitempty"`
	Verbose        bool   `mapstructure:"verbose"          yaml:"verbose,omitempty"`
	ServerURL      string `mapstructure:"server"           yaml:"server,omitempty"`
	FWVersion      string `mapstructure:"fw_version"       yaml:"fw_version,omitempty"`
}

var viperInitialized bool

func ResetViperState() {
	viper.Reset()
	viperInitialized = false
}

func InitViper() {
	if viperInitialized {
		return
	}
	viperInitialized = true

	prefix := productEnvPrefix()
	configEnv := productConfigEnvVar()

	viper.SetDefault("run.timeout", 120)
	viper.SetDefault("run.output", "runs")
	viper.SetDefault("run.dut_id", "DUT001")
	viper.SetDefault("run.board", productShortName())
	viper.SetDefault("run.verbose", true)
	viper.SetDefault("instruments.baud", 230400)
	viper.SetDefault("platform.base_url", "https://platform.anandfactory.com")

	setNonEmpty("station.name", StationID)
	setNonEmpty("station.id", ANFStationUUID)
	setNonEmpty("station.location", StationLocation)
	setNonEmpty("station.operator", StationOperator)
	setNonEmpty("station.board_revision", BoardRev)
	setNonEmpty("station.token", ANFToken)
	setNonEmpty("station.product_id", ANFProductID)
	setNonEmpty("station.revision_id", ANFRevisionID)
	setNonEmpty("station.stt_service_id", ANFSTTProvider)
	setNonEmpty("station.vision_service_id", ANFVisionProvider)
	setNonEmpty("build.git_sha", GitSHA)
	setNonEmpty("build.app_hash", AppHash)
	setNonEmpty("build.net_hash", NetHash)
	setNonEmpty("build.version", Version)
	setNonEmpty("build.companion_version", CompanionVersion)
	setNonEmpty("platform.mode", BuildMode)
	setNonEmpty("platform.base_url", ANFBaseURL)
	setNonEmpty("platform.program_id", ANFProgramID)
	setNonEmpty("platform.public_key", ANFPublicKey)

	// Config: $OMI_CONFIG or ./config.yaml — single file, everything in one place.
	loadedConfig = ""
	configPath := "config.yaml"
	if p := os.Getenv(configEnv); p != "" {
		configPath = p
	}
	if _, err := os.Stat(configPath); err == nil {
		viper.SetConfigFile(configPath)
		if err := viper.ReadInConfig(); err != nil {
			fmt.Fprintf(os.Stderr, "WARNING: config file error: %v\n", err)
		} else {
			loadedConfig = configPath
		}
	}
	configSearchPaths = []string{configPath}

	viper.SetEnvPrefix(prefix)
	viper.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	viper.AutomaticEnv()

	viper.BindEnv("station.name", prefix+"_STATION_ID")
	viper.BindEnv("station.id", "ANF_STATION_ID")
	viper.BindEnv("station.location", prefix+"_STATION_LOCATION")
	viper.BindEnv("station.operator", prefix+"_OPERATOR")
	viper.BindEnv("station.board_revision", "BOARD_REV")
	viper.BindEnv("station.token", "ANF_TOKEN")
	viper.BindEnv("station.product_id", "ANF_PRODUCT_ID")
	viper.BindEnv("station.revision_id", "ANF_REVISION_ID")
	viper.BindEnv("station.stt_service_id", "ANF_STT_PROVIDER")
	viper.BindEnv("station.vision_service_id", "ANF_VISION_PROVIDER")
	viper.BindEnv("instruments.programmer", prefix+"_PROGRAMMER")
	viper.BindEnv("instruments.ble", prefix+"_BLE")
	viper.BindEnv("instruments.camera", prefix+"_CAMERA")
	viper.BindEnv("instruments.speaker", prefix+"_SPEAKER")
	viper.BindEnv("instruments.phone", prefix+"_PHONE")
	viper.BindEnv("instruments.uart", prefix+"_UART_PORT")
	viper.BindEnv("instruments.baud", prefix+"_UART_BAUD")
	viper.BindEnv("calibration.camera_crop", prefix+"_CAMERA_CROP")
	viper.BindEnv("run.timeout", prefix+"_TIMEOUT")
	viper.BindEnv("run.dut_id", prefix+"_DUT_ID")
	viper.BindEnv("run.output", prefix+"_OUTPUT")
	viper.BindEnv("run.no_flash", prefix+"_NO_FLASH")
	viper.BindEnv("run.no_upload", prefix+"_NO_UPLOAD")
	viper.BindEnv("run.no_encrypt", prefix+"_NO_ENCRYPT")
	viper.BindEnv("run.verbose", prefix+"_VERBOSE")
	viper.BindEnv("platform.mode", "BUILD_MODE")
	viper.BindEnv("platform.base_url", "ANF_BASE_URL")
	viper.BindEnv("platform.program_id", "ANF_PROGRAM_ID")
	viper.BindEnv("platform.public_key", "ANF_PUBLIC_KEY")

	SyncVarsFromViper()
}

func setNonEmpty(key, val string) {
	if val != "" {
		viper.SetDefault(key, val)
	}
}

func SyncVarsFromViper() {
	StationID = viper.GetString("station.name")
	StationLocation = viper.GetString("station.location")
	StationOperator = viper.GetString("station.operator")
	ANFStationUUID = viper.GetString("station.id")
	BoardRev = viper.GetString("station.board_revision")
	ANFToken = viper.GetString("station.token")
	ANFProductID = viper.GetString("station.product_id")
	ANFRevisionID = viper.GetString("station.revision_id")
	ANFSTTProvider = viper.GetString("station.stt_service_id")
	ANFVisionProvider = viper.GetString("station.vision_service_id")
	GitSHA = viper.GetString("build.git_sha")
	AppHash = viper.GetString("build.app_hash")
	NetHash = viper.GetString("build.net_hash")
	Version = viper.GetString("build.version")
	CompanionVersion = viper.GetString("build.companion_version")
	BuildMode = viper.GetString("platform.mode")
	ANFBaseURL = viper.GetString("platform.base_url")
	ANFProgramID = viper.GetString("platform.program_id")
	ANFPublicKey = viper.GetString("platform.public_key")
}

func ConfigToRunContext(fs *pflag.FlagSet) *RunContext {
	viper.BindPFlags(fs)

	var cfg StationYAML
	viper.Unmarshal(&cfg)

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
		Baud:           cfg.Instruments.Baud,
		Timeout:        viper.GetInt("run.timeout"),
		DutID:          viper.GetString("run.dut_id"),
		Board:          viper.GetString("run.board"),
		OutputDir:      viper.GetString("run.output"),
		NoFlash:        viper.GetBool("run.no_flash"),
		NoUpload:       viper.GetBool("run.no_upload"),
		NoEncrypt:      viper.GetBool("run.no_encrypt"),
		PreserveState:  viper.GetBool("run.preserve_uicr"),
		ContinueOnFail: viper.GetBool("run.continue_on_fail"),
		FWVersion:      viper.GetString("run.fw_version"),
		ServerURL:      viper.GetString("run.server"),
		Verbose:        viper.GetBool("run.verbose"),
		Meta:           map[string]string{},
	}

	for k, v := range cfg.Meta {
		ctx.Meta[k] = v
	}

	ctx.Instruments, ctx.VisionCalibration = buildInstrumentsFromConfig(cfg)

	if ctx.Instruments.UART != nil {
		ctx.UARTPort = ctx.Instruments.UART.Port()
	}
	if p := os.Getenv(productEnvPrefix() + "_UART_PORT"); p != "" {
		ctx.UARTPort = p
	}

	if only, _ := fs.GetString("only"); only != "" {
		ctx.OnlyGroups = strings.Split(only, ",")
	}
	if skip, _ := fs.GetString("skip"); skip != "" {
		ctx.SkipGroups = strings.Split(skip, ",")
	}

	return ctx
}

func buildInstrumentsFromConfig(cfg StationYAML) (*InstrumentSet, *VisionCalibration) {
	flags := InstrumentFlags{
		Programmer: ParseInstrumentSpec(cfg.Instruments.Programmer),
		BLE:        ParseInstrumentSpec(cfg.Instruments.BLE),
		Speaker:    ParseInstrumentSpec(cfg.Instruments.Speaker),
		Camera:     ParseInstrumentSpec(cfg.Instruments.Camera),
		Power:      ParseInstrumentSpec(cfg.Instruments.Power),
	}

	if cfg.Instruments.UART != "" && flags.Programmer.Address == "" && flags.Programmer.Transport == "" {
		flags.Programmer.Address = cfg.Instruments.UART
	}

	if cfg.Instruments.UART != "" && flags.UART.Backend == "" {
		flags.UART.Backend = cfg.Instruments.UART
	}

	if cfg.Instruments.Phone != "" {
		flags.Phone = true
	}
	flags.ApplyPhoneShorthand()

	detected := DetectAllInstruments()
	flags.AutoDetect(detected)

	set, err := flags.BuildInstrumentSet(cfg.Instruments.Baud)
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

var (
	loadedConfig      string
	configSearchPaths []string
)

func CmdConfig() {
	if loadedConfig != "" {
		fmt.Printf("# loaded from: %s\n\n", loadedConfig)
		data, err := os.ReadFile(loadedConfig)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error reading %s: %v\n", loadedConfig, err)
			os.Exit(1)
		}
		fmt.Print(string(data))
		return
	}

	fmt.Println("# no config.yaml found")
	fmt.Println("# create one from the example:")
	fmt.Println("#   cp config.yaml.example config.yaml")
	fmt.Println()
	fmt.Print(configExample)
}

func LoadedConfig() string { return loadedConfig }

//go:embed embed/config.yaml.example
var configExample string

func GetConfigExample() string { return configExample }


func SaveConfigYAML(path string, cfg StationYAML) error {
	data, err := yaml.Marshal(cfg)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0644)
}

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
