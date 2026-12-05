package station

import (
	"embed"
	"strings"
)

type Phase interface {
	Info() PhaseInfo
	Run(ctx *RunContext) (*PhaseResult, error)
	Doctor()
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

type PhaseResult struct {
	Results    []TestResult
	RawLines   []string
	Meta       map[string]string
	GroupOrder []string
}

// ApplyPhaseName prefixes all results and GroupOrder with "phaseName > ".
// Use this for phases that don't go through NodeCtx (e.g., system phase).
func (r *PhaseResult) ApplyPhaseName(phaseName string) {
	for i := range r.Results {
		PrefixGroup(&r.Results[i], phaseName)
	}
	for i, g := range r.GroupOrder {
		if !strings.HasPrefix(g, phaseName+" > ") {
			r.GroupOrder[i] = phaseName + " > " + g
		}
	}
}

func (r *PhaseResult) Verdict() string {
	for _, t := range r.Results {
		if t.Verdict == "FAIL" {
			return "FAIL"
		}
		if t.Verdict == "SKIP" && !t.Optional {
			return "FAIL"
		}
	}
	return "PASS"
}

func (r *PhaseResult) Summary() FCTSummary {
	s := FCTSummary{Total: len(r.Results)}
	for _, t := range r.Results {
		switch t.Verdict {
		case "PASS":
			s.Pass++
		case "FAIL":
			s.Fail++
		case "SKIP":
			s.Skip++
		}
	}
	if s.Fail > 0 {
		s.Verdict = "FAIL"
	} else {
		for _, t := range r.Results {
			if t.Verdict == "SKIP" && !t.Optional {
				s.Verdict = "FAIL"
				return s
			}
		}
		s.Verdict = "PASS"
	}
	return s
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
