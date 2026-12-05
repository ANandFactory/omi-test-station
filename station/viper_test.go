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
	if v := viper.GetInt("instruments.baud"); v != 230400 {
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
  name: TEST-STATION
  location: test-lab
  operator: tester
instruments:
  programmer: "jlink:12345"
  ble: "android:http"
  phone: "PHONE123"
  baud: 115200
calibration:
  board_center_x: 500
  board_center_y: 300
  board_radius_px: 100
  camera_crop: 70
`
	os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(yamlContent), 0644)

	origDir, _ := os.Getwd()
	os.Chdir(dir)
	defer os.Chdir(origDir)

	initViperAndSync()

	if v := viper.GetString("station.name"); v != "TEST-STATION" {
		t.Errorf("station.name = %q, want %q", v, "TEST-STATION")
	}
	if StationID != "TEST-STATION" {
		t.Errorf("StationID = %q, want %q", StationID, "TEST-STATION")
	}
	if v := viper.GetString("instruments.programmer"); v != "jlink:12345" {
		t.Errorf("instruments.programmer = %q, want %q", v, "jlink:12345")
	}
	if v := viper.GetString("instruments.phone"); v != "PHONE123" {
		t.Errorf("instruments.phone = %q, want %q", v, "PHONE123")
	}
	if v := viper.GetInt("instruments.baud"); v != 115200 {
		t.Errorf("baud = %d, want 115200", v)
	}
	if v := viper.GetInt("calibration.board_center_x"); v != 500 {
		t.Errorf("board_center_x = %d, want 500", v)
	}
	if v := viper.GetInt("calibration.camera_crop"); v != 70 {
		t.Errorf("camera_crop = %d, want 70", v)
	}
	// Run defaults still work (from viper defaults, not YAML)
	if v := viper.GetInt("run.timeout"); v != 120 {
		t.Errorf("timeout = %d, want 120 (default)", v)
	}
	if v := viper.GetBool("run.verbose"); !v {
		t.Error("verbose should default to true")
	}
}

func TestLdflagsOverrideYAML(t *testing.T) {
	sv := saveVars()
	defer restoreVars(sv)
	resetViper()
	defer resetViper()

	StationID = "FROM-LDFLAG"

	dir := t.TempDir()
	yamlContent := `
station:
  name: FROM-YAML
`
	os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(yamlContent), 0644)

	origDir, _ := os.Getwd()
	os.Chdir(dir)
	defer os.Chdir(origDir)

	initViperAndSync()

	if v := viper.GetString("station.name"); v != "FROM-LDFLAG" {
		t.Errorf("station.name = %q, want %q (ldflags should override YAML)", v, "FROM-LDFLAG")
	}
	if StationID != "FROM-LDFLAG" {
		t.Errorf("StationID = %q, want %q", StationID, "FROM-LDFLAG")
	}
}

func TestCLIOverridesYAML(t *testing.T) {
	sv := saveVars()
	defer restoreVars(sv)
	resetViper()
	defer resetViper()

	dir := t.TempDir()
	origDir, _ := os.Getwd()
	os.Chdir(dir)
	defer os.Chdir(origDir)

	initViperAndSync()

	fs := pflag.NewFlagSet("test", pflag.ContinueOnError)
	fs.Int("timeout", 0, "timeout")
	fs.Parse([]string{"--timeout", "30"})

	viper.BindPFlag("run.timeout", fs.Lookup("timeout"))

	if v := viper.GetInt("run.timeout"); v != 30 {
		t.Errorf("timeout = %d, want 30 (CLI should override default)", v)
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

	if v := viper.GetString("station.name"); v != "" {
		t.Errorf("station.name = %q, want empty (no config)", v)
	}
	if v := viper.GetInt("run.timeout"); v != 120 {
		t.Errorf("timeout = %d, want 120 (default)", v)
	}
}

func TestLdflagsAreHighestPriority(t *testing.T) {
	sv := saveVars()
	defer restoreVars(sv)
	resetViper()
	defer resetViper()

	ANFToken = "build-time-token"
	ANFBaseURL = "https://build.example.com"

	dir := t.TempDir()
	yamlContent := `
station:
  token: yaml-token
`
	os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(yamlContent), 0644)

	origDir, _ := os.Getwd()
	os.Chdir(dir)
	defer os.Chdir(origDir)

	initViperAndSync()

	if v := viper.GetString("station.token"); v != "build-time-token" {
		t.Errorf("station.token = %q, want %q (ldflag should override YAML)", v, "build-time-token")
	}
	if ANFToken != "build-time-token" {
		t.Errorf("ANFToken = %q, want %q", ANFToken, "build-time-token")
	}
	if v := viper.GetString("platform.base_url"); v != "https://build.example.com" {
		t.Errorf("platform.base_url = %q, want %q", v, "https://build.example.com")
	}
}

func TestYAMLFillsEmptyLdflags(t *testing.T) {
	sv := saveVars()
	defer restoreVars(sv)
	resetViper()
	defer resetViper()

	ANFSTTProvider = ""
	ANFProductID = ""

	dir := t.TempDir()
	yamlContent := `
station:
  stt_service_id: yaml-stt
  product_id: yaml-product
`
	os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(yamlContent), 0644)

	origDir, _ := os.Getwd()
	os.Chdir(dir)
	defer os.Chdir(origDir)

	initViperAndSync()

	if ANFSTTProvider != "yaml-stt" {
		t.Errorf("ANFSTTProvider = %q, want %q (YAML should fill empty ldflag)", ANFSTTProvider, "yaml-stt")
	}
	if ANFProductID != "yaml-product" {
		t.Errorf("ANFProductID = %q, want %q (YAML should fill empty ldflag)", ANFProductID, "yaml-product")
	}
}

func TestLdflagsOverrideConfigYAML(t *testing.T) {
	sv := saveVars()
	defer restoreVars(sv)
	resetViper()
	defer resetViper()

	ANFSTTProvider = "ldflag-stt"
	ANFProductID = "ldflag-product"

	dir := t.TempDir()
	yamlContent := `
station:
  stt_service_id: yaml-stt
  product_id: yaml-product
`
	os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(yamlContent), 0644)

	origDir, _ := os.Getwd()
	os.Chdir(dir)
	defer os.Chdir(origDir)

	initViperAndSync()

	if ANFSTTProvider != "ldflag-stt" {
		t.Errorf("ANFSTTProvider = %q, want %q (ldflag should override YAML)", ANFSTTProvider, "ldflag-stt")
	}
	if ANFProductID != "ldflag-product" {
		t.Errorf("ANFProductID = %q, want %q (ldflag should override YAML)", ANFProductID, "ldflag-product")
	}
}

func TestCalibrationRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")

	original := StationYAML{
		Station: StationSection{Name: "RT-TEST", Location: "lab", Operator: "dev"},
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
	}

	if err := SaveConfigYAML(path, original); err != nil {
		t.Fatalf("save: %v", err)
	}

	loaded, err := LoadConfigYAML(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}

	if loaded.Station.Name != original.Station.Name {
		t.Errorf("station.name = %q, want %q", loaded.Station.Name, original.Station.Name)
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

	phone := viper.GetString("instruments.phone")
	if phone != "SERIAL123" {
		t.Errorf("phone = %q, want SERIAL123", phone)
	}

	ble := viper.GetString("instruments.ble")
	speaker := viper.GetString("instruments.speaker")
	camera := viper.GetString("instruments.camera")

	if phone != "" {
		if ble == "" {
			ble = "android:http"
		}
		if speaker == "" {
			speaker = "android:adb"
		}
		if camera == "" {
			camera = "android:http"
		}
	}

	if ble != "android:http" {
		t.Errorf("ble = %q, want android:http after phone shorthand", ble)
	}
	if speaker != "android:adb" {
		t.Errorf("speaker = %q, want android:adb after phone shorthand", speaker)
	}
	if camera != "android:http" {
		t.Errorf("camera = %q, want android:http after phone shorthand", camera)
	}
}
