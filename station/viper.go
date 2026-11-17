package station

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/pflag"
	"github.com/spf13/viper"
	"go.yaml.in/yaml/v3"
)

// StationYAML is the unified config struct for config.yaml.
// Priority: defaults < config.yaml < OMI_*/ANF_* env vars < CLI flags.
type StationYAML struct {
	Station     StationSection     `mapstructure:"station"     yaml:"station"`
	Instruments InstrumentsSection `mapstructure:"instruments" yaml:"instruments"`
	Calibration CalibrationSection `mapstructure:"calibration" yaml:"calibration"`
	Run         RunSection         `mapstructure:"run"         yaml:"run"`
	Platform    PlatformSection    `mapstructure:"platform"    yaml:"platform"`
	Build       BuildSection       `mapstructure:"build"       yaml:"build"`
}

type PlatformSection struct {
	Mode           string            `mapstructure:"mode"            yaml:"mode,omitempty"`
	BaseURL        string            `mapstructure:"base_url"        yaml:"base_url,omitempty"`
	ProgramID      string            `mapstructure:"program_id"      yaml:"program_id,omitempty"`
	Token          string            `mapstructure:"token"            yaml:"token,omitempty"`
	PublicKey      string            `mapstructure:"public_key"       yaml:"public_key,omitempty"`
	ProductID      string            `mapstructure:"product_id"       yaml:"product_id,omitempty"`
	RevisionID     string            `mapstructure:"revision_id"      yaml:"revision_id,omitempty"`
	STTProvider    string            `mapstructure:"stt_provider"     yaml:"stt_provider,omitempty"`
	VisionProvider string            `mapstructure:"vision_provider"  yaml:"vision_provider,omitempty"`
	Programs       map[string]string `mapstructure:"programs"         yaml:"programs,omitempty"`
	Stations       map[string]string `mapstructure:"stations"         yaml:"stations,omitempty"`
	RepoURL        string            `mapstructure:"repo_url"         yaml:"repo_url,omitempty"`
	RepoRef        string            `mapstructure:"repo_ref"         yaml:"repo_ref,omitempty"`
}

type BuildSection struct {
	GitSHA           string            `mapstructure:"git_sha"            yaml:"git_sha,omitempty"`
	AppHash          string            `mapstructure:"app_hash"           yaml:"app_hash,omitempty"`
	NetHash          string            `mapstructure:"net_hash"           yaml:"net_hash,omitempty"`
	Version          string            `mapstructure:"version"            yaml:"version,omitempty"`
	CompanionVersion string            `mapstructure:"companion_version"  yaml:"companion_version,omitempty"`
	CompanionAPKHash string            `mapstructure:"companion_apk_hash" yaml:"companion_apk_hash,omitempty"`
	Phases           map[string]string `mapstructure:"phases"             yaml:"phases,omitempty"`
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

	// 1. Defaults — run options
	viper.SetDefault("run.timeout", 120)
	viper.SetDefault("run.output", "runs")
	viper.SetDefault("run.dut_id", "DUT001")
	viper.SetDefault("run.board", "Omi CV1")
	viper.SetDefault("run.verbose", true)
	viper.SetDefault("instruments.uart.baud", 230400)

	// 1b. Defaults — seed from ldflags (build-time values become lowest priority)
	setNonEmpty("station.id", StationID)
	setNonEmpty("station.location", StationLocation)
	setNonEmpty("station.operator", StationOperator)
	setNonEmpty("build.git_sha", GitSHA)
	setNonEmpty("build.app_hash", AppHash)
	setNonEmpty("build.net_hash", NetHash)
	setNonEmpty("build.version", Version)
	setNonEmpty("build.companion_version", CompanionVersion)
	setNonEmpty("build.companion_apk_hash", CompanionAPKHash)
	setNonEmpty("platform.mode", BuildMode)
	setNonEmpty("platform.base_url", ANFBaseURL)
	setNonEmpty("platform.program_id", ANFProgramID)
	setNonEmpty("platform.token", ANFToken)
	setNonEmpty("platform.public_key", ANFPublicKey)
	setNonEmpty("platform.product_id", ANFProductID)
	setNonEmpty("platform.revision_id", ANFRevisionID)
	setNonEmpty("platform.stt_provider", ANFSTTProvider)
	setNonEmpty("platform.vision_provider", ANFVisionProvider)

	// 2. Config file search: OMI_CONFIG env → CWD → user config dir
	//    macOS: ~/Library/Application Support/omi-test-station/
	//    Linux: ~/.config/omi-test-station/
	//    Windows: %AppData%/omi-test-station/
	configPaths := []string{}
	if p := os.Getenv("OMI_CONFIG"); p != "" {
		configPaths = append(configPaths, p)
	}
	configPaths = append(configPaths, "config.yaml")
	if cfgDir, err := os.UserConfigDir(); err == nil {
		configPaths = append(configPaths, filepath.Join(cfgDir, "omi-test-station", "config.yaml"))
	}
	loadedConfig = ""
	for _, cp := range configPaths {
		if _, err := os.Stat(cp); err == nil {
			viper.SetConfigFile(cp)
			if err := viper.ReadInConfig(); err != nil {
				fmt.Fprintf(os.Stderr, "WARNING: config file error: %v\n", err)
			} else {
				loadedConfig = cp
				fmt.Printf("  Config: %s\n", cp)
			}
			break
		}
	}
	configSearchPaths = configPaths

	// 3. Environment variables (higher priority than config file)
	viper.SetEnvPrefix("OMI")
	viper.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	viper.AutomaticEnv()

	// Station + instruments + run env bindings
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

	// Platform env bindings (ANF_* prefix, not OMI_*)
	viper.BindEnv("platform.mode", "BUILD_MODE")
	viper.BindEnv("platform.base_url", "ANF_BASE_URL")
	viper.BindEnv("platform.program_id", "ANF_PROGRAM_ID")
	viper.BindEnv("platform.token", "ANF_TOKEN")
	viper.BindEnv("platform.public_key", "ANF_PUBLIC_KEY")
	viper.BindEnv("platform.product_id", "ANF_PRODUCT_ID")
	viper.BindEnv("platform.revision_id", "ANF_REVISION_ID")
	viper.BindEnv("platform.stt_provider", "ANF_STT_PROVIDER")
	viper.BindEnv("platform.vision_provider", "ANF_VISION_PROVIDER")

	// 4. Sync resolved values back to package-level vars
	SyncVarsFromViper()
}

func setNonEmpty(key, val string) {
	if val != "" {
		viper.SetDefault(key, val)
	}
}

// SyncVarsFromViper writes the resolved Viper state back to package-level vars.
// This lets existing code read station.ANFToken etc. without changing 150+ call sites.
func SyncVarsFromViper() {
	StationID = viper.GetString("station.id")
	StationLocation = viper.GetString("station.location")
	StationOperator = viper.GetString("station.operator")
	if v := viper.GetString("station.platform_id"); v != "" {
		ANFStationUUID = v
	}
	GitSHA = viper.GetString("build.git_sha")
	AppHash = viper.GetString("build.app_hash")
	NetHash = viper.GetString("build.net_hash")
	Version = viper.GetString("build.version")
	CompanionVersion = viper.GetString("build.companion_version")
	CompanionAPKHash = viper.GetString("build.companion_apk_hash")
	BuildMode = viper.GetString("platform.mode")
	ANFBaseURL = viper.GetString("platform.base_url")
	ANFProgramID = viper.GetString("platform.program_id")
	ANFToken = viper.GetString("platform.token")
	ANFPublicKey = viper.GetString("platform.public_key")
	ANFProductID = viper.GetString("platform.product_id")
	ANFRevisionID = viper.GetString("platform.revision_id")
	ANFSTTProvider = viper.GetString("platform.stt_provider")
	ANFVisionProvider = viper.GetString("platform.vision_provider")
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

var (
	loadedConfig      string
	configSearchPaths []string
)

// CmdConfig shows config file location, search paths, and key settings.
func CmdConfig() {
	fmt.Println("=== Station Config ===")
	fmt.Println()

	fmt.Println("Search order:")
	for i, p := range configSearchPaths {
		marker := "  "
		if p == loadedConfig {
			marker = "→ "
		}
		exists := "not found"
		if _, err := os.Stat(p); err == nil {
			if p == loadedConfig {
				exists = "loaded"
			} else {
				exists = "exists (shadowed)"
			}
		}
		fmt.Printf("  %s%d. %s  (%s)\n", marker, i+1, p, exists)
	}

	if loadedConfig == "" {
		fmt.Println("\n  WARNING: No config file found!")
		if p, err := UserConfigPath(); err == nil {
			fmt.Printf("  Create one: cp config.yaml.example %s\n", p)
		}
		return
	}

	fmt.Println()
	fmt.Println("Station:")
	fmt.Printf("  ID:       %s\n", viper.GetString("station.id"))
	fmt.Printf("  Location: %s\n", viper.GetString("station.location"))
	fmt.Printf("  Operator: %s\n", viper.GetString("station.operator"))

	fmt.Println()
	fmt.Println("Instruments:")
	fmt.Printf("  Programmer: %s\n", viper.GetString("instruments.programmer"))
	fmt.Printf("  BLE:        %s\n", viper.GetString("instruments.ble"))
	fmt.Printf("  Camera:     %s\n", viper.GetString("instruments.camera"))
	fmt.Printf("  Speaker:    %s\n", viper.GetString("instruments.speaker"))
	fmt.Printf("  Phone:      %s\n", viper.GetString("instruments.phone"))

	fmt.Println()
	fmt.Println("Calibration:")
	cx := viper.GetInt("calibration.board_center_x")
	cy := viper.GetInt("calibration.board_center_y")
	r := viper.GetInt("calibration.board_radius_px")
	crop := viper.GetInt("calibration.camera_crop")
	if cx > 0 || cy > 0 {
		fmt.Printf("  Board center: (%d, %d)  radius: %dpx\n", cx, cy, r)
		fmt.Printf("  Camera crop:  %d%%\n", crop)
	} else {
		fmt.Println("  Not calibrated — run: calibrate --phone")
	}

	if p, err := UserConfigPath(); err == nil {
		fmt.Printf("\nUser config dir: %s\n", filepath.Dir(p))
	}
}

// UserConfigDir returns the platform-appropriate config directory for omi-test-station.
// Creates the directory if it doesn't exist.
func UserConfigDir() (string, error) {
	cfgDir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(cfgDir, "omi-test-station")
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", err
	}
	return dir, nil
}

// UserConfigPath returns the full path to the user's config.yaml.
func UserConfigPath() (string, error) {
	dir, err := UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "config.yaml"), nil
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
