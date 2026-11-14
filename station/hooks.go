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

type CustomAllFunc func(ctx *RunContext) error

type DoctorFunc func()

type PhaseHooks struct {
	PostTest   PostTestFunc
	CustomTest CustomTestFunc
	CustomAll  CustomAllFunc
	Doctor     DoctorFunc

	// Extra flags to register on the "run" and "all" flag sets
	RegisterRunFlags func(ctx *RunContext)
	RegisterAllFlags func(ctx *RunContext)

	// Scripts embedded FS — extracted to temp dir before run, path set on ctx.ScriptsDir
	ScriptsFS *embed.FS
	// Prefix inside the embed.FS (e.g. "embed/scripts")
	ScriptsPrefix string

	// GoldenJSON for flash-golden phase integrity verification
	GoldenJSON []byte

	// Skip UART test entirely (phase manages its own test execution)
	SkipUART bool
	// Skip preflight provisioning check
	SkipPreflight bool
	// Skip flash in "all" pipeline (phase manages its own flashing)
	SkipFlash bool
}
