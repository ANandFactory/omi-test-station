package station

import (
	"fmt"
	"strings"
	"time"
)

// Capability represents an instrument or resource a TestNode needs.
type Capability string

const (
	CapBLE         Capability = "ble"
	CapBLEConn     Capability = "ble.conn"
	CapCamera      Capability = "camera"
	CapAudio       Capability = "audio"
	CapProgrammer  Capability = "programmer"
	CapUART        Capability = "uart"
	CapProbeSerial Capability = "jlink"
	CapPhone       Capability = "phone"
	CapPower       Capability = "power"
)

// NodeResult holds the outcome of walking a single TestNode.
type NodeResult struct {
	NodeID   string
	Verdict  string // PASS, FAIL, SKIP
	Detail   string
	Duration time.Duration
	Results  []TestResult
}

// TestNode is the universal building block for test structure.
// A Phase is a TestNode. A Group is a TestNode. A Step is a TestNode.
// Leaf nodes have Run set; branch nodes have Children.
type TestNode struct {
	ID   string
	Name string
	Tag  string // for --only/--skip filtering (e.g. "ble", "led", "ota")

	Requires []Capability

	Setup    func(*PhaseCtx) error
	Run      func(*PhaseCtx) // leaf execution — adds results to PhaseCtx
	Teardown func(*PhaseCtx) // always runs, even after failure
	Children []*TestNode
}

// PhaseCtx is the execution context passed through the tree walk.
type PhaseCtx struct {
	RunCtx       *RunContext
	Caps         map[Capability]bool
	Results      []TestResult
	Meta         map[string]string
	Artifacts    []string
	RunDir       string
	PhaseName    string
	failed       bool
	currentGroup string
}

// NewPhaseCtx creates a PhaseCtx from a RunContext with auto-detected capabilities.
func NewPhaseCtx(rc *RunContext) *PhaseCtx {
	caps := map[Capability]bool{}

	if rc.Instruments != nil {
		if rc.Instruments.BLE != nil {
			caps[CapBLE] = true
		}
		if rc.Instruments.Camera != nil {
			caps[CapCamera] = true
		}
		if rc.Instruments.Audio != nil {
			caps[CapAudio] = true
		}
		if rc.Instruments.Programmer != nil {
			caps[CapProgrammer] = true
		}
		if rc.Instruments.UART != nil {
			caps[CapUART] = true
		}
		if rc.Instruments.CompanionPhone != "" {
			caps[CapPhone] = true
		}
		if rc.Instruments.Power != nil {
			caps[CapPower] = true
		}
	}
	if rc.ProbeSerial != "" {
		caps[CapProgrammer] = true
	}

	return &PhaseCtx{
		RunCtx:  rc,
		Caps:    caps,
		Results: nil,
		Meta:    map[string]string{},
		RunDir:  rc.RunDir,
	}
}

// Init resets the PhaseCtx from a RunContext, detecting capabilities.
func (pc *PhaseCtx) Init(rc *RunContext) {
	*pc = *NewPhaseCtx(rc)
}

// TestResults returns the accumulated test results.
func (pc *PhaseCtx) TestResults() []TestResult { return pc.Results }

// TestMeta returns the accumulated metadata.
func (pc *PhaseCtx) TestMeta() map[string]string {
	if pc.Meta == nil {
		return map[string]string{}
	}
	return pc.Meta
}

// AddResult appends a test result to the context.
// Empty Group is filled from currentGroup (set by tagged parent nodes).
// When PhaseName is set, the group is auto-prefixed as "PhaseName > Group".
func (nc *PhaseCtx) AddResult(r TestResult) {
	if r.Group == "" && nc.currentGroup != "" {
		r.Group = nc.currentGroup
	}
	if nc.PhaseName != "" && r.Group != "" && !strings.HasPrefix(r.Group, nc.PhaseName+" > ") {
		r.Group = nc.PhaseName + " > " + r.Group
	}
	if r.Phase == "" && nc.PhaseName != "" {
		r.Phase = nc.PhaseName
	}
	nc.Results = append(nc.Results, r)
	if r.Verdict == "FAIL" || (r.Verdict == "SKIP" && !r.Optional) {
		nc.failed = true
	}
}

// AddSkip adds a SKIP result for a node.
func (nc *PhaseCtx) AddSkip(testID, detail string) {
	nc.AddResult(TestResult{
		TestID:  testID,
		Verdict: "SKIP",
		Detail:  detail,
		Group:   nc.currentGroup,
	})
}

// Walk executes a TestNode tree with the uniform lifecycle:
//  1. Check CanRun (capabilities + tag filter)
//  2. Setup (if present)
//  3. Run children (branch) or Run (leaf)
//  4. Teardown (always, even after failure)
func Walk(node *TestNode, nc *PhaseCtx) NodeResult {
	t0 := time.Now()
	nr := NodeResult{NodeID: node.ID}

	if !canRun(node, nc) {
		nr.Verdict = "SKIP"
		nr.Detail = skipReason(node, nc)
		nr.Duration = time.Since(t0)
		return nr
	}

	prevGroup := nc.currentGroup
	if node.Tag != "" {
		nc.currentGroup = node.Name
	}

	var setupErr error
	if node.Setup != nil {
		setupStart := time.Now()
		setupErr = node.Setup(nc)
		setupEnd := time.Now()
		if setupErr != nil {
			nr.Verdict = "FAIL"
			nr.Detail = fmt.Sprintf("setup failed: %v", setupErr)
			nc.AddResult(TestResult{
				TestID:     node.ID + "_setup",
				Verdict:    "FAIL",
				Detail:     fmt.Sprintf("setup failed: %v", setupErr),
				StartMs:    setupStart.UnixMilli(),
				EndMs:      setupEnd.UnixMilli(),
				DurationMs: int(setupEnd.UnixMilli() - setupStart.UnixMilli()),
			})
		} else {
			nc.AddResult(TestResult{
				TestID:     node.ID + "_setup",
				Verdict:    "PASS",
				StartMs:    setupStart.UnixMilli(),
				EndMs:      setupEnd.UnixMilli(),
				DurationMs: int(setupEnd.UnixMilli() - setupStart.UnixMilli()),
			})
		}
	}

	if setupErr != nil {
		// already handled above
	} else if node.Run != nil {
		beforeCount := len(nc.Results)
		startMs := time.Now().UnixMilli()
		node.Run(nc)
		endMs := time.Now().UnixMilli()
		added := len(nc.Results) - beforeCount
		if added == 0 {
			nc.AddResult(TestResult{
				TestID:  node.ID,
				Verdict: "FAIL",
				Detail:  "test step produced no result",
			})
			added = 1
		}
		if added > 1 {
			fmt.Printf("  WARNING: node %q produced %d results (expected 1)\n", node.ID, added)
		}
		for i := beforeCount; i < len(nc.Results); i++ {
			r := &nc.Results[i]
			if r.TestID == "" {
				r.TestID = node.ID
			}
			if r.StartMs == 0 {
				r.StartMs = startMs
			}
			if r.EndMs == 0 {
				r.EndMs = endMs
			}
			r.DurationMs = int(r.EndMs - r.StartMs)
		}
		nr.Verdict = "PASS"
	} else if len(node.Children) > 0 {
		allSkipped := true
		for _, child := range node.Children {
			if nc.failed {
				skipNode(child, nc, "skipped: device already failed")
				continue
			}
			cr := Walk(child, nc)
			if cr.Verdict == "FAIL" {
				nr.Verdict = "FAIL"
			}
			if cr.Verdict != "SKIP" {
				allSkipped = false
			}
		}
		if nr.Verdict == "" {
			if allSkipped {
				nr.Verdict = "SKIP"
			} else {
				nr.Verdict = "PASS"
			}
		}
	} else {
		nr.Verdict = "PASS"
	}

	if node.Teardown != nil {
		tdStart := time.Now()
		node.Teardown(nc)
		tdEnd := time.Now()
		nc.AddResult(TestResult{
			TestID:     node.ID + "_teardown",
			Verdict:    "PASS",
			StartMs:    tdStart.UnixMilli(),
			EndMs:      tdEnd.UnixMilli(),
			DurationMs: int(tdEnd.UnixMilli() - tdStart.UnixMilli()),
		})
	}

	nc.currentGroup = prevGroup
	nr.Duration = time.Since(t0)
	nr.Results = nc.Results
	return nr
}

// skipNode emits SKIP results for a node and all its leaf descendants.
func skipNode(node *TestNode, nc *PhaseCtx, detail string) {
	if node.Run != nil {
		now := time.Now().UnixMilli()
		nc.AddResult(TestResult{
			TestID:   node.ID,
			Verdict:  "SKIP",
			Detail:   detail,
			Optional: true,
			StartMs:  now,
			EndMs:    now,
		})
		return
	}
	for _, child := range node.Children {
		skipNode(child, nc, detail)
	}
}

func canRun(node *TestNode, nc *PhaseCtx) bool {
	for _, cap := range node.Requires {
		if !nc.Caps[cap] {
			return false
		}
	}
	if node.Tag != "" {
		return ShouldRunGroup(nc.RunCtx, node.Tag)
	}
	return true
}

func skipReason(node *TestNode, nc *PhaseCtx) string {
	for _, cap := range node.Requires {
		if !nc.Caps[cap] {
			return fmt.Sprintf("requires %s", cap)
		}
	}
	if node.Tag != "" {
		if len(nc.RunCtx.OnlyGroups) > 0 {
			return fmt.Sprintf("excluded by --only (tag=%s)", node.Tag)
		}
		return fmt.Sprintf("excluded by --skip (tag=%s)", node.Tag)
	}
	return "unknown"
}

// ShouldRunGroup checks whether a test group should run based on --only/--skip filters.
func ShouldRunGroup(ctx *RunContext, group string) bool {
	if len(ctx.OnlyGroups) > 0 {
		for _, g := range ctx.OnlyGroups {
			if g == group {
				return true
			}
		}
		return false
	}
	for _, g := range ctx.SkipGroups {
		if g == group {
			return false
		}
	}
	return true
}

// PrintTree prints the node tree with indentation for debugging.
func PrintTree(node *TestNode, indent int) {
	prefix := strings.Repeat("  ", indent)
	tag := ""
	if node.Tag != "" {
		tag = fmt.Sprintf(" [%s]", node.Tag)
	}
	caps := ""
	if len(node.Requires) > 0 {
		var cs []string
		for _, c := range node.Requires {
			cs = append(cs, string(c))
		}
		caps = fmt.Sprintf(" (needs: %s)", strings.Join(cs, ","))
	}
	kind := "group"
	if node.Run != nil {
		kind = "step"
	}
	if len(node.Children) == 0 && node.Run == nil {
		kind = "noop"
	}
	fmt.Printf("%s%s %s — %s%s%s\n", prefix, kind, node.ID, node.Name, tag, caps)
	for _, child := range node.Children {
		PrintTree(child, indent+1)
	}
}

// PrefixGroup prepends "phaseName > " to a TestResult's Group field.
func PrefixGroup(r *TestResult, phaseName string) {
	if r.Phase == "" {
		r.Phase = phaseName
	}
	if r.Group != "" && !strings.HasPrefix(r.Group, phaseName+" > ") {
		r.Group = phaseName + " > " + r.Group
	}
}

// ApplyPhaseName prefixes all results' Group and Phase with phaseName.
func (nc *PhaseCtx) ApplyPhaseName(phaseName string) {
	for i := range nc.Results {
		PrefixGroup(&nc.Results[i], phaseName)
		if nc.Results[i].Phase == "" {
			nc.Results[i].Phase = phaseName
		}
	}
}

// GroupOrder returns unique group names in the order they appear in results.
func (nc *PhaseCtx) GroupOrder() []string {
	seen := map[string]bool{}
	var order []string
	for _, r := range nc.Results {
		if r.Group != "" && !seen[r.Group] {
			seen[r.Group] = true
			order = append(order, r.Group)
		}
	}
	return order
}

// Verdict returns PASS if all results passed, FAIL otherwise.
func (nc *PhaseCtx) Verdict() string {
	for _, t := range nc.Results {
		if t.Verdict == "FAIL" {
			return "FAIL"
		}
		if t.Verdict == "SKIP" && !t.Optional {
			return "FAIL"
		}
	}
	return "PASS"
}

// Summary returns pass/fail/skip counts as a RunSummary.
func (nc *PhaseCtx) Summary() RunSummary {
	s := RunSummary{Total: len(nc.Results)}
	for _, t := range nc.Results {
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
		for _, t := range nc.Results {
			if t.Verdict == "SKIP" && !t.Optional {
				s.Verdict = "FAIL"
				return s
			}
		}
		s.Verdict = "PASS"
	}
	return s
}

// Summarize returns pass/fail/skip counts from results.
func Summarize(results []TestResult) (passed, failed, skipped int) {
	for _, r := range results {
		switch r.Verdict {
		case "PASS":
			passed++
		case "FAIL":
			failed++
		default:
			skipped++
		}
	}
	return
}
