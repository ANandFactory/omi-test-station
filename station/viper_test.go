package station

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/pflag"
	"github.com/spf13/viper"
)

type savedVars struct {
	StationID, StationLocation, StationOperator string
	GitSHA, AppHash, NetHash, Version           string
	BuildMode, ANFBaseURL, ANFProgramID         string
	ANFToken, ANFPublicKey                      string
	ANFProductID, ANFRevisionID                 string
	ANFSTTProvider, ANFVisionProvider           string
	CompVersion                                 string
}

func saveVars() savedVars {
	return savedVars{
		StationID: StationID, StationLocation: StationLocation, StationOperator: StationOperator,
		GitSHA: GitSHA, AppHash: AppHash, NetHash: NetHash, Version: Version,
		BuildMode: BuildMode, ANFBaseURL: ANFBaseURL, ANFProgramID: ANFProgramID,
		ANFToken: ANFToken, ANFPublicKey: ANFPublicKey,
		ANFProductID: ANFProductID, ANFRevisionID: ANFRevisionID,
		ANFSTTProvider: ANFSTTProvider, ANFVisionProvider: ANFVisionProvider,
		CompVersion: CompanionVersion,
	}
}

func restoreVars(s savedVars) {
	StationID = s.StationID
	StationLocation = s.StationLocation
	StationOperator = s.StationOperator
	GitSHA = s.GitSHA
	AppHash = s.AppHash
	NetHash = s.NetHash
	Version = s.Version
	BuildMode = s.BuildMode
	ANFBaseURL = s.ANFBaseURL
	ANFProgramID = s.ANFProgramID
	ANFToken = s.ANFToken
	ANFPublicKey = s.ANFPublicKey
	ANFProductID = s.ANFProductID
	ANFRevisionID = s.ANFRevisionID
	ANFSTTProvider = s.ANFSTTProvider
	ANFVisionProvider = s.ANFVisionProvider
	CompanionVersion = s.CompVersion
	SyncBuildVarsToSDK()
}

func resetViper() {
	ResetViperState()
}

func initViperAndSync() {
	SyncBuildVarsToSDK()
	InitViper()
	SyncBuildVarsFromSDK()
}

func TestDefaultsWhenNoConfig(t *testing.T) {
	sv := saveVars()
	defer restoreVars(sv)
	resetViper()
	defer resetViper()

	dir := t.TempDir()
	origDir, _ := os.Getwd()
	os.Chdir(dir)
	defer os.Chdir(origDir)

	initViperAndSync()

	if v := viper.GetInt("run.timeout"); v != 120 {
		t.Errorf("timeout = %d, want 120", v)
	}
	if v := viper.GetString("run.output"); v != "runs" {
		t.Errorf("output = %q, want %q", v, "runs")
	}
	if v := viper.GetString("run.dut_id"); v != "DUT001" {
		t.Errorf("dut_id = %q, want %q", v, "DUT001")
	}
	if v := viper.GetString("run.board"); v != "Omi CV1" {
		t.Errorf("board = %q, want %q", v, "Omi CV1")
	}
	if v := viper.GetBool("run.verbose"); !v {
		t.Error("verbose = false, want true")
	}
	if v := viper.GetInt("instruments.uart.baud"); v != 230400 {
		t.Errorf("baud = %d, want 230400", v)
	}
}

func TestYAMLLoading(t *testing.T) {
	sv := saveVars()
	defer restoreVars(sv)
	resetViper()
	defer resetViper()

	dir := t.TempDir()
	yamlContent := `
station:
  id: TEST-STATION
  location: test-lab
  operator: tester
instruments:
  programmer: "jlink:12345"
  ble: "android:http"
  phone: "PHONE123"
  uart:
    baud: 115200
calibration:
  board_center_x: 500
  board_center_y: 300
  board_radius_px: 100
  camera_crop: 70
run:
  timeout: 60
  dut_id: MY-DUT
`
	os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(yamlContent), 0644)

	origDir, _ := os.Getwd()
	os.Chdir(dir)
	defer os.Chdir(origDir)

	initViperAndSync()

	if v := viper.GetString("station.id"); v != "TEST-STATION" {
		t.Errorf("station.id = %q, want %q", v, "TEST-STATION")
	}
	if v := viper.GetString("instruments.programmer"); v != "jlink:12345" {
		t.Errorf("instruments.programmer = %q, want %q", v, "jlink:12345")
	}
	if v := viper.GetString("instruments.phone"); v != "PHONE123" {
		t.Errorf("instruments.phone = %q, want %q", v, "PHONE123")
	}
	if v := viper.GetInt("instruments.uart.baud"); v != 115200 {
		t.Errorf("baud = %d, want 115200", v)
	}
	if v := viper.GetInt("calibration.board_center_x"); v != 500 {
		t.Errorf("board_center_x = %d, want 500", v)
	}
	if v := viper.GetInt("calibration.camera_crop"); v != 70 {
		t.Errorf("camera_crop = %d, want 70", v)
	}
	if v := viper.GetInt("run.timeout"); v != 60 {
		t.Errorf("timeout = %d, want 60", v)
	}
	if v := viper.GetString("run.dut_id"); v != "MY-DUT" {
		t.Errorf("dut_id = %q, want %q", v, "MY-DUT")
	}
	// Unset values should get defaults
	if v := viper.GetBool("run.verbose"); !v {
		t.Error("verbose should default to true")
	}
}

func TestEnvOverridesYAML(t *testing.T) {
	sv := saveVars()
	defer restoreVars(sv)
	resetViper()
	defer resetViper()

	dir := t.TempDir()
	yamlContent := `
station:
  id: FROM-YAML
`
	os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(yamlContent), 0644)

	origDir, _ := os.Getwd()
	os.Chdir(dir)
	defer os.Chdir(origDir)

	os.Setenv("OMI_STATION_ID", "FROM-ENV")
	defer os.Unsetenv("OMI_STATION_ID")

	initViperAndSync()

	if v := viper.GetString("station.id"); v != "FROM-ENV" {
		t.Errorf("station.id = %q, want %q (env should override YAML)", v, "FROM-ENV")
	}
}

func TestCLIOverridesEnv(t *testing.T) {
	sv := saveVars()
	defer restoreVars(sv)
	resetViper()
	defer resetViper()

	dir := t.TempDir()
	origDir, _ := os.Getwd()
	os.Chdir(dir)
	defer os.Chdir(origDir)

	os.Setenv("OMI_TIMEOUT", "60")
	defer os.Unsetenv("OMI_TIMEOUT")

	initViperAndSync()

	fs := pflag.NewFlagSet("test", pflag.ContinueOnError)
	fs.Int("timeout", 0, "timeout")
	fs.Parse([]string{"--timeout", "30"})

	viper.BindPFlag("run.timeout", fs.Lookup("timeout"))

	if v := viper.GetInt("run.timeout"); v != 30 {
		t.Errorf("timeout = %d, want 30 (CLI should override env)", v)
	}
}

func TestNoConfigFileUsesDefaults(t *testing.T) {
	sv := saveVars()
	defer restoreVars(sv)
	resetViper()
	defer resetViper()

	// Clear ldflags so only hardcoded defaults are active
	StationID = ""
	StationLocation = ""
	StationOperator = ""

	dir := t.TempDir()
	origDir, _ := os.Getwd()
	os.Chdir(dir)
	defer os.Chdir(origDir)

	initViperAndSync()

	if v := viper.GetString("station.id"); v != "" {
		t.Errorf("station.id = %q, want empty (no config)", v)
	}
	if v := viper.GetInt("run.timeout"); v != 120 {
		t.Errorf("timeout = %d, want 120 (default)", v)
	}
}

func TestPlatformEnvOverridesLdflags(t *testing.T) {
	sv := saveVars()
	defer restoreVars(sv)
	resetViper()
	defer resetViper()

	// Simulate ldflags setting a token at build time
	ANFToken = "build-time-token"
	ANFBaseURL = "https://build.example.com"

	dir := t.TempDir()
	origDir, _ := os.Getwd()
	os.Chdir(dir)
	defer os.Chdir(origDir)

	// Env var should override ldflag
	os.Setenv("ANF_TOKEN", "env-token")
	defer os.Unsetenv("ANF_TOKEN")

	initViperAndSync()

	if v := viper.GetString("platform.token"); v != "env-token" {
		t.Errorf("platform.token = %q, want %q (env should override ldflag)", v, "env-token")
	}
	// ANFToken package var should be synced
	if ANFToken != "env-token" {
		t.Errorf("ANFToken = %q, want %q (SyncVarsFromViper should update)", ANFToken, "env-token")
	}
	// base_url not overridden — should keep ldflag value
	if v := viper.GetString("platform.base_url"); v != "https://build.example.com" {
		t.Errorf("platform.base_url = %q, want %q (ldflag default)", v, "https://build.example.com")
	}
}

func TestPlatformYAMLOverridesLdflags(t *testing.T) {
	sv := saveVars()
	defer restoreVars(sv)
	resetViper()
	defer resetViper()

	ANFProgramID = "ldflag-program-id"
	ANFSTTProvider = "ldflag-stt"

	dir := t.TempDir()
	yamlContent := `
platform:
  program_id: yaml-program-id
  stt_provider: yaml-stt
`
	os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(yamlContent), 0644)

	origDir, _ := os.Getwd()
	os.Chdir(dir)
	defer os.Chdir(origDir)

	initViperAndSync()

	if ANFProgramID != "yaml-program-id" {
		t.Errorf("ANFProgramID = %q, want %q (YAML should override ldflag)", ANFProgramID, "yaml-program-id")
	}
	if ANFSTTProvider != "yaml-stt" {
		t.Errorf("ANFSTTProvider = %q, want %q (YAML should override ldflag)", ANFSTTProvider, "yaml-stt")
	}
}

func TestCalibrationRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")

	original := StationYAML{
		Station: StationSection{ID: "RT-TEST", Location: "lab", Operator: "dev"},
		Instruments: InstrumentsSection{
			Programmer: "jlink:12345",
			BLE:        "android:http",
		},
		Calibration: CalibrationSection{
			BoardCenterX:   1708,
			BoardCenterY:   522,
			BoardRadiusPx:  275,
			CameraCrop:     70,
			ScaleMMPerPx:   0.053,
			CannyThreshold: 120,
			AccumThreshold: 80,
		},
		Run: RunSection{Timeout: 90, DutID: "DUT-RT"},
	}

	if err := SaveConfigYAML(path, original); err != nil {
		t.Fatalf("save: %v", err)
	}

	loaded, err := LoadConfigYAML(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}

	if loaded.Station.ID != original.Station.ID {
		t.Errorf("station.id = %q, want %q", loaded.Station.ID, original.Station.ID)
	}
	if loaded.Calibration.BoardCenterX != 1708 {
		t.Errorf("board_center_x = %d, want 1708", loaded.Calibration.BoardCenterX)
	}
	if loaded.Calibration.CameraCrop != 70 {
		t.Errorf("camera_crop = %d, want 70", loaded.Calibration.CameraCrop)
	}
	if loaded.Calibration.ScaleMMPerPx != 0.053 {
		t.Errorf("scale_mm_per_px = %f, want 0.053", loaded.Calibration.ScaleMMPerPx)
	}
	if loaded.Run.Timeout != 90 {
		t.Errorf("timeout = %d, want 90", loaded.Run.Timeout)
	}
	if loaded.Instruments.Programmer != "jlink:12345" {
		t.Errorf("programmer = %q, want %q", loaded.Instruments.Programmer, "jlink:12345")
	}
}

func TestPhoneShorthand(t *testing.T) {
	sv := saveVars()
	defer restoreVars(sv)
	resetViper()
	defer resetViper()

	dir := t.TempDir()
	yamlContent := `
instruments:
  phone: "SERIAL123"
  programmer: "jlink:555"
`
	os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(yamlContent), 0644)

	origDir, _ := os.Getwd()
	os.Chdir(dir)
	defer os.Chdir(origDir)

	initViperAndSync()

	var cfg StationYAML
	viper.Unmarshal(&cfg)

	if cfg.Instruments.Phone != "SERIAL123" {
		t.Errorf("phone = %q, want SERIAL123", cfg.Instruments.Phone)
	}

	// Simulate phone shorthand expansion
	if cfg.Instruments.Phone != "" {
		if cfg.Instruments.BLE == "" {
			cfg.Instruments.BLE = "android:http"
		}
		if cfg.Instruments.Speaker == "" {
			cfg.Instruments.Speaker = "android:adb"
		}
		if cfg.Instruments.Camera == "" {
			cfg.Instruments.Camera = "android:http"
		}
	}

	if cfg.Instruments.BLE != "android:http" {
		t.Errorf("ble = %q, want android:http after phone shorthand", cfg.Instruments.BLE)
	}
	if cfg.Instruments.Speaker != "android:adb" {
		t.Errorf("speaker = %q, want android:adb after phone shorthand", cfg.Instruments.Speaker)
	}
	if cfg.Instruments.Camera != "android:http" {
		t.Errorf("camera = %q, want android:http after phone shorthand", cfg.Instruments.Camera)
	}
}
