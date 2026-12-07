package station

import (
	"context"
	"fmt"
	"time"
)

// Instrument is the base interface for all test instruments.
// Every instrument has a lifecycle: Open → use → Close.
type Instrument interface {
	Name() string
	Open(ctx context.Context) error
	Close() error
	IsOpen() bool
}

// Programmer controls debug probe or flash tool operations.
// Implementations: J-Link (nrfjprog), esptool (USB-CDC), custom fixture.
type Programmer interface {
	Instrument

	Flash(images []string, opts FlashOpts) error
	Recover(target string) error
	Reset() error
	Verify(imagePath, target string) error
	ReadMemory(addr uint32, size int) ([]byte, error)
	WriteMemory(addr uint32, val uint32) error
	ProbeSerial() string
}

type FlashOpts struct {
	FullErase     bool
	RecoverDebug  bool
	PreserveState bool
	SkipVerify    bool
	SkipNetCore   bool
	Extra         map[string]bool
}

// DUTIdentifier reads device identity from hardware.
// Implementations: J-Link memory reads (nRF), esptool eFuse (ESP32), fixture.
type DUTIdentifier interface {
	Instrument

	ReadSerial() string
	ReadChipUID() string
	ReadBoardRev() string
	ReadHardwareIDs() HardwareIDs
	HasCachedIdentity() bool
}

// UARTTransport provides serial command/response communication with the DUT.
// Implementations: J-Link VCOM, USB-CDC (ESP32), fixture UART.
type UARTTransport interface {
	Instrument

	Port() string
	Send(cmd string) error
	ReadLine() (string, error)
	Flush() error
	SetTimeout(ms int)
}

// BLEHost provides BLE central operations for connecting to the DUT.
// Config A: bleak (Python). Config B: Android phone via adb. Config C: BLE dongle or fixture.
type BLEHost interface {
	Instrument

	Scan(ctx context.Context, timeout int) ([]BLEDevice, error)
	Connect(ctx context.Context, addr string) (BLEConnection, error)
}

type BLEDevice struct {
	Address   string
	Name      string
	RSSI      int
	RawAdvert []byte
}

type BLEConnection interface {
	DiscoverServices() ([]BLEService, error)
	ReadCharacteristic(uuid string) ([]byte, error)
	WriteCharacteristic(uuid string, data []byte) error
	EnableNotifications(uuid string, handler func(data []byte)) error
	MTU() int
	Disconnect() error
}

type BLEService struct {
	UUID            string
	Characteristics []BLECharacteristic
}

type BLECharacteristic struct {
	UUID       string
	Properties []string
}

// Camera captures images of the DUT for visual verification (LED color, label, etc.).
// Config A: USB webcam or Mac built-in. Config B: Android phone camera. Config C: fixture camera.
type Camera interface {
	Instrument

	Capture() (ImageFrame, error)
	CaptureToFile(path string) error
}

type ImageFrame struct {
	Width  int
	Height int
	Format string
	Data   []byte
}

// AudioOutput plays sound near the DUT for acoustic and microphone tests.
// Config A: Mac speaker via afplay. Config B: Android phone speaker. Config C: fixture speaker.
type AudioOutput interface {
	Instrument

	PlayFile(path string) error
	PlayTone(freqHz int, durationMs int) error
	Stop() error
}

// PowerProfiler measures current draw via an external power analyzer.
type PowerProfiler interface {
	Instrument

	SetVoltage(mV int) error
	PowerOn() error
	PowerOff() error
	// Measure captures current for sampleSec after settleSec settle time.
	// If csvPath is non-empty, raw samples are written as CSV (Timestamp_us,Current_uA).
	Measure(settleSec, sampleSec float64, csvPath string) (*PowerSamples, error)
}

// PowerSamples holds aggregated current measurement statistics.
type PowerSamples struct {
	Count    int     `json:"count"`
	MeanUA   float64 `json:"mean_ua"`
	MedianUA float64 `json:"median_ua"`
	MinUA    float64 `json:"min_ua"`
	MaxUA    float64 `json:"max_ua"`
	StdevUA  float64 `json:"stdev_ua"`
	P5UA     float64 `json:"p5_ua"`
	P95UA    float64 `json:"p95_ua"`
	P99UA    float64 `json:"p99_ua"`
}

// InstrumentSet holds all instruments for a station configuration.
type InstrumentSet struct {
	Programmer    Programmer
	DUTIdentifier DUTIdentifier
	UART          UARTTransport
	BLE           BLEHost
	Camera        Camera
	Audio         AudioOutput
	Power         PowerProfiler

	CompanionPhone string // non-empty when companion app was started; used for teardown
}

// Capabilities describes what instruments a phase needs.
type Capabilities struct {
	Programmer    Requirement
	DUTIdentifier Requirement
	UART          Requirement
	BLE           Requirement
	Camera        Requirement
	AudioOutput   Requirement
	PowerProfiler Requirement
}

type Requirement int

const (
	NotNeeded Requirement = iota
	Required
	Optional
)

func (s *InstrumentSet) allInstruments() []Instrument {
	var out []Instrument
	for _, inst := range []Instrument{
		s.Programmer, s.DUTIdentifier, s.UART, s.BLE,
		s.Camera, s.Audio, s.Power,
	} {
		if inst != nil {
			out = append(out, inst)
		}
	}
	return out
}

// OpenAll opens all non-nil instruments in order.
func (s *InstrumentSet) OpenAll(ctx context.Context) error {
	for _, inst := range s.allInstruments() {
		if err := inst.Open(ctx); err != nil {
			s.CloseAll()
			return fmt.Errorf("open %s: %w", inst.Name(), err)
		}
	}
	return nil
}

// PhaseTeardown resets BLE state between sequential pipeline phases.
// Mac: toggles Bluetooth to clear CoreBluetooth cache, then reopens BLE.
// Android: re-establishes ADB port forwarding (drops during J-Link USB activity).
func (s *InstrumentSet) PhaseTeardown(ctx context.Context) {
	if s.BLE == nil {
		return
	}

	fmt.Println("  Phase teardown: resetting BLE state...")

	if s.BLE.IsOpen() {
		s.BLE.Close()
	}

	ToggleBluetooth()

	if err := s.BLE.Open(ctx); err != nil {
		fmt.Printf("  WARNING: BLE reopen after teardown: %v\n", err)
	}

	if s.CompanionPhone != "" {
		EnsureCompanionAlive(s.CompanionPhone)
	}

	time.Sleep(2 * time.Second)
}

// EnsureCompanion verifies the companion app is healthy and restarts it if not.
func (s *InstrumentSet) EnsureCompanion() bool {
	if s.CompanionPhone == "" {
		return false
	}
	return EnsureCompanionAlive(s.CompanionPhone)
}

// CloseAll closes all open instruments in reverse order and stops the companion app.
func (s *InstrumentSet) CloseAll() error {
	if s.CompanionPhone != "" {
		fmt.Println("  [teardown] Stopping companion app...")
		StopCompanionApp(s.CompanionPhone)
	}

	all := s.allInstruments()
	var errs []error
	for i := len(all) - 1; i >= 0; i-- {
		if all[i].IsOpen() {
			if err := all[i].Close(); err != nil {
				errs = append(errs, fmt.Errorf("close %s: %w", all[i].Name(), err))
			}
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("%d instruments failed to close", len(errs))
	}
	return nil
}

// CheckCapabilities validates that this instrument set satisfies a phase's requirements.
func (s *InstrumentSet) CheckCapabilities(caps Capabilities) error {
	checks := []struct {
		name string
		req  Requirement
		have bool
	}{
		{"Programmer", caps.Programmer, s.Programmer != nil},
		{"DUTIdentifier", caps.DUTIdentifier, s.DUTIdentifier != nil},
		{"UART", caps.UART, s.UART != nil},
		{"BLE", caps.BLE, s.BLE != nil},
		{"Camera", caps.Camera, s.Camera != nil},
		{"AudioOutput", caps.AudioOutput, s.Audio != nil},
		{"PowerProfiler", caps.PowerProfiler, s.Power != nil},
	}
	var missing []string
	for _, c := range checks {
		if c.req == Required && !c.have {
			missing = append(missing, c.name)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("station missing required instruments: %v", missing)
	}
	return nil
}

// HasCapability returns true if the named optional instrument is available.
func (s *InstrumentSet) HasCapability(name string) bool {
	switch name {
	case "camera":
		return s.Camera != nil
	case "audio":
		return s.Audio != nil
	case "ble":
		return s.BLE != nil
	case "power":
		return s.Power != nil
	default:
		return false
	}
}

// InstrumentInfo describes one instrument for reporting.
type InstrumentInfo struct {
	Role    string `json:"role"`
	Name    string `json:"name"`
	Version string `json:"version,omitempty"`
	Backend string `json:"backend,omitempty"`
	Address string `json:"address,omitempty"`
}

// InstrumentDetail provides backend, address, and version for the instrument list.
// Instruments that implement this get richer reporting.
type InstrumentDetail interface {
	Backend() string
	Address() string
}

// InstrumentVersioner is optionally implemented by instruments that can
// report their version (firmware, driver, or library).
type InstrumentVersioner interface {
	Version() string
}

// Describe returns a structured summary of all active instruments.
func (s *InstrumentSet) Describe() []InstrumentInfo {
	type entry struct {
		role string
		inst Instrument
	}
	entries := []entry{
		{"programmer", s.Programmer},
		{"dut_identifier", s.DUTIdentifier},
		{"uart", s.UART},
		{"ble_host", s.BLE},
		{"camera", s.Camera},
		{"audio_output", s.Audio},
		{"power_profiler", s.Power},
	}
	var out []InstrumentInfo
	for _, e := range entries {
		if e.inst != nil {
			info := InstrumentInfo{Role: e.role, Name: e.inst.Name()}
			if d, ok := e.inst.(InstrumentDetail); ok {
				info.Backend = d.Backend()
				info.Address = d.Address()
			}
			if v, ok := e.inst.(InstrumentVersioner); ok {
				info.Version = v.Version()
			}
			out = append(out, info)
		}
	}
	return out
}
