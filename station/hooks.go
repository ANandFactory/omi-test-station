package station

import "embed"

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
