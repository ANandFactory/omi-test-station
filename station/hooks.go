package station

import "embed"

type RunContext struct {
	Phase      PhaseConfig
	RunDir     string
	DutID      string
	Board      string
	OutputDir  string
	JLink      string
	UARTPort   string
	Baud       int
	Timeout    int
	FWVersion  string
	RunID      string
	NoEncrypt  bool
	NoFlash    bool
	NoUpload   bool
	PreserveUICR bool
	ServerURL  string

	// Populated during run for hooks to use
	SetupResults []TestResult
	UARTResults  []TestResult
	Meta         map[string]string
	HWIDs        HardwareIDs
	DeviceID     string
	SerialNumber string

	// Scripts extracted from embed.FS (cleaned up after run)
	ScriptsDir string
}

type PostTestFunc func(ctx *RunContext) ([]TestResult, error)

type CustomTestFunc func(ctx *RunContext) ([]TestResult, map[string]string, error)

type DoctorFunc func()

type PhaseHooks struct {
	PostTest   PostTestFunc
	CustomTest CustomTestFunc
	Doctor     DoctorFunc

	RegisterRunFlags func(ctx *RunContext)

	ScriptsFS     *embed.FS
	ScriptsPrefix string

	GoldenJSON []byte

	SkipUART      bool
	SkipPreflight bool
	SkipFlash     bool
}
