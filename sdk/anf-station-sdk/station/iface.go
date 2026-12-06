package station

import (
	"embed"
)

type Phase interface {
	Info() PhaseInfo
	Run(ctx *RunContext) error
	Doctor()

	TestResults() []TestResult
	TestMeta() map[string]string
	Verdict() string
	Summary() FCTSummary
	GroupOrder() []string
	ApplyPhaseName(name string)
}

type PhaseInfo struct {
	ID           string
	Name         string
	FullName     string
	Stage        string
	Purpose      string
	BinaryName   string
	Capabilities Capabilities

	RequiresFullErase bool
	CausesDebugLock   bool

	FirmwareImages map[string][]byte

	// EmbeddedFiles lists all files baked into this phase binary.
	// Key is the relative path for dump output (e.g. "firmware/merged.hex").
	// AppHex/NetHex/GoldenJSON are also included here for dump completeness.
	EmbeddedFiles map[string][]byte
}

func (p PhaseInfo) AppHex() []byte {
	if p.FirmwareImages == nil {
		return nil
	}
	if hex, ok := p.FirmwareImages["app"]; ok {
		return hex
	}
	return p.FirmwareImages["merged.hex"]
}

func (p PhaseInfo) NetHex() []byte {
	if p.FirmwareImages == nil {
		return nil
	}
	if hex, ok := p.FirmwareImages["net"]; ok {
		return hex
	}
	return p.FirmwareImages["merged_CPUNET.hex"]
}

func (p PhaseInfo) GoldenJSON() []byte {
	if p.FirmwareImages == nil {
		return nil
	}
	return p.FirmwareImages["golden.json"]
}


type UARTConfig struct {
	Commands   []string
	StartMark  string
	EndPrefix  string
	MetaPrefix string
	AudioMap   map[string]AudioPlayback
}

type ScriptsEmbed struct {
	FS     embed.FS
	Prefix string
}
