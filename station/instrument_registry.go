package station

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"runtime"
)

// StationConfig describes a station's instrument configuration.
// Loaded from station.json (or embedded at build time in future).
type StationConfig struct {
	Station     StationIdentity   `json:"station"`
	Instruments InstrumentConfigs `json:"instruments"`
}

type StationIdentity struct {
	ID       string `json:"id"`
	Location string `json:"location"`
	Operator string `json:"operator"`
}

type InstrumentConfigs struct {
	Programmer ProgrammerConfig `json:"programmer"`
	UART       UARTInstrConfig  `json:"uart"`
	BLE        BLEConfig        `json:"ble"`
	Power      PowerConfig      `json:"power"`
	Camera     CameraConfig     `json:"camera"`
	Audio      AudioConfig      `json:"audio"`
	Actuator   ActuatorConfig   `json:"actuator"`
	Phone      PhoneConfig      `json:"phone"`
}

type PhoneConfig struct {
	Serial string `json:"serial"`
}

type ProgrammerConfig struct {
	Type   string `json:"type"`
	Serial string `json:"serial"`
}

type UARTInstrConfig struct {
	Type string `json:"type"`
	Port string `json:"port"`
	Baud int    `json:"baud"`
}

type BLEConfig struct {
	Type string `json:"type"`
}

type PowerConfig struct {
	Type string `json:"type"`
}

type CameraConfig struct {
	Type   string `json:"type"`
	Device string `json:"device"`
}

type AudioConfig struct {
	Type string `json:"type"`
}

type ActuatorConfig struct {
	Type string `json:"type"`
}

// Registry constructs InstrumentSets from configuration.
type Registry struct{}

// NewRegistry creates a new instrument registry.
func NewRegistry() *Registry {
	return &Registry{}
}

// FromConfig builds an InstrumentSet from a StationConfig.
func (r *Registry) FromConfig(cfg StationConfig) (*InstrumentSet, error) {
	set := &InstrumentSet{}

	baud := cfg.Instruments.UART.Baud
	if baud == 0 {
		baud = 230400
	}

	switch cfg.Instruments.Programmer.Type {
	case "jlink", "":
		serial := cfg.Instruments.Programmer.Serial
		set.Programmer = NewJLinkProgrammer(serial)
		set.DUTIdentifier = NewJLinkDUTIdentifier(serial)
		set.UART = NewJLinkUART(serial, baud)
	default:
		return nil, fmt.Errorf("unknown programmer type: %q", cfg.Instruments.Programmer.Type)
	}

	phoneSer := cfg.Instruments.Phone.Serial

	switch cfg.Instruments.BLE.Type {
	case "bleak", "mac":
		set.BLE = NewMacBLEHost()
	case "android":
		set.BLE = NewAndroidBLEHost(phoneSer)
	case "none", "":
		// no BLE
	default:
		return nil, fmt.Errorf("unknown BLE type: %q", cfg.Instruments.BLE.Type)
	}

	switch cfg.Instruments.Camera.Type {
	case "mac", "usb":
		set.Camera = NewMacCamera(cfg.Instruments.Camera.Device)
	case "android":
		set.Camera = NewAndroidCamera(phoneSer)
	case "none", "":
		// no camera
	default:
		return nil, fmt.Errorf("unknown camera type: %q", cfg.Instruments.Camera.Type)
	}

	switch cfg.Instruments.Audio.Type {
	case "mac", "afplay":
		set.Audio = NewMacAudioOutput()
	case "android":
		set.Audio = NewAndroidAudioOutput(phoneSer)
	case "none", "":
		// no audio
	default:
		return nil, fmt.Errorf("unknown audio type: %q", cfg.Instruments.Audio.Type)
	}

	switch cfg.Instruments.Actuator.Type {
	case "human", "prompt":
		set.Actuator = NewHumanActuator()
	case "none", "":
		// no actuator
	default:
		return nil, fmt.Errorf("unknown actuator type: %q", cfg.Instruments.Actuator.Type)
	}

	return set, nil
}

// FromRunContext builds an InstrumentSet from the existing RunContext fields.
// This bridges old-style CLI flags to the instrument system.
func (r *Registry) FromRunContext(ctx *RunContext) *InstrumentSet {
	baud := ctx.Baud
	if baud == 0 {
		baud = 230400
	}

	var set *InstrumentSet
	if runtime.GOOS == "darwin" {
		set = NewMacInstrumentSet(ctx.JLink, baud, "")
	} else {
		set = NewJLinkInstrumentSet(ctx.JLink, baud)
	}

	if ctx.UARTPort != "" {
		if ju, ok := set.UART.(*JLinkUART); ok {
			ju.port = ctx.UARTPort
		}
	}

	return set
}

// LoadStationConfig reads a station configuration file.
func LoadStationConfig(path string) (StationConfig, error) {
	var cfg StationConfig
	data, err := os.ReadFile(path)
	if err != nil {
		return cfg, fmt.Errorf("read station config %s: %w", path, err)
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return cfg, fmt.Errorf("parse station config %s: %w", path, err)
	}
	return cfg, nil
}

// DefaultInstrumentSet creates a platform-appropriate InstrumentSet using auto-detection.
// On macOS: full Mac Mini set (J-Link + BLE + Audio + Camera + Actuator).
// On Linux: J-Link only (BLE/Audio/Camera provided by Android or fixture).
func DefaultInstrumentSet() *InstrumentSet {
	if runtime.GOOS == "darwin" {
		return NewMacInstrumentSet("", 230400, "")
	}
	return NewJLinkInstrumentSet("", 230400)
}

// OpenInstrumentsFromContext creates and opens instruments from RunContext.
// Returns the set and a cleanup function.
func OpenInstrumentsFromContext(ctx *RunContext) (*InstrumentSet, func(), error) {
	reg := NewRegistry()
	set := reg.FromRunContext(ctx)

	bgCtx := context.Background()
	if err := set.OpenAll(bgCtx); err != nil {
		return nil, nil, err
	}

	cleanup := func() {
		set.CloseAll()
	}

	return set, cleanup, nil
}
