package station

import "embed"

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

	// RequiresEraseAll: this phase needs --recover (ERASEALL) before flashing (e.g. Provision).
	RequiresEraseAll bool
	// CausesAPROTECT: this phase's firmware enables APPROTECT after boot.
	// The orchestrator will auto-insert a re-provision step before the next phase.
	CausesAPROTECT bool

	AppHex     []byte
	NetHex     []byte
	GoldenJSON []byte

	// EmbeddedFiles lists all files baked into this phase binary.
	// Key is the relative path for dump output (e.g. "firmware/merged.hex").
	// AppHex/NetHex/GoldenJSON are also included here for dump completeness.
	EmbeddedFiles map[string][]byte
}

type PhaseResult struct {
	Results    []TestResult
	RawLines   []string
	Meta       map[string]string
	GroupOrder []string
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
