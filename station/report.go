package station

import (
	"encoding/json"
	"fmt"
	"html"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type reportPhase struct {
	Name      string
	Verdict   string
	Duration  float64
	SubGroups []reportSubGroup
}

type reportSubGroup struct {
	Name    string
	Verdict string
	Tests   []TestResult
}

func GeneratePipelineReport(runDir string) error {
	resultsPath := filepath.Join(runDir, "manufacturing_results.json")
	manifestPath := filepath.Join(runDir, "manifest.json")

	resultsData, err := os.ReadFile(resultsPath)
	if err != nil {
		return fmt.Errorf("read results: %w", err)
	}
	manifestData, err := os.ReadFile(manifestPath)
	if err != nil {
		return fmt.Errorf("read manifest: %w", err)
	}

	var results FCTResults
	if err := json.Unmarshal(resultsData, &results); err != nil {
		return fmt.Errorf("parse results: %w", err)
	}

	var manifest RunManifest
	if err := json.Unmarshal(manifestData, &manifest); err != nil {
		return fmt.Errorf("parse manifest: %w", err)
	}

	phases := buildPhaseHierarchy(results.Results, results.GroupOrder)

	reportHTML := renderPipelineHTML(phases, manifest, results)
	outputPath := filepath.Join(runDir, "pipeline_report.html")
	if err := os.WriteFile(outputPath, []byte(reportHTML), 0644); err != nil {
		return fmt.Errorf("write report: %w", err)
	}
	fmt.Printf("  Pipeline report: %s\n", outputPath)
	return nil
}

func buildPhaseHierarchy(tests []TestResult, groupOrder []string) []reportPhase {
	phaseOrder := []string{"Setup", "Provision", "FCT", "System", "Flash Golden", "Teardown"}
	phaseMap := map[string]*reportPhase{}

	for _, name := range phaseOrder {
		phaseMap[name] = &reportPhase{Name: name}
	}

	// Map "Pipeline > Setup" → Setup, "FCT > SPI NOR Flash" → FCT.SPI NOR Flash, etc.
	phaseAliases := map[string]string{
		"Pipeline":     "Setup",
		"Flash Golden": "Flash Golden",
	}

	for _, g := range groupOrder {
		parts := strings.SplitN(g, " > ", 2)
		phaseName := parts[0]
		subName := "Tests"
		if len(parts) == 2 {
			subName = parts[1]
		}

		if alias, ok := phaseAliases[phaseName]; ok {
			phaseName = alias
		}

		// "Pipeline > Teardown" → Teardown phase
		if parts[0] == "Pipeline" && len(parts) == 2 && parts[1] == "Teardown" {
			phaseName = "Teardown"
			subName = "Cleanup"
		}
		// "Pipeline > Setup" → Setup phase
		if parts[0] == "Pipeline" && len(parts) == 2 && parts[1] == "Setup" {
			phaseName = "Setup"
			subName = "Station"
		}

		p := phaseMap[phaseName]
		if p == nil {
			p = &reportPhase{Name: phaseName}
			phaseMap[phaseName] = p
			phaseOrder = append(phaseOrder, phaseName)
		}
		p.SubGroups = append(p.SubGroups, reportSubGroup{Name: subName})
	}

	// Assign tests to sub-groups (create sub-group on the fly if not in groupOrder)
	for _, t := range tests {
		parts := strings.SplitN(t.Group, " > ", 2)
		phaseName := parts[0]
		subName := "Tests"
		if len(parts) == 2 {
			subName = parts[1]
		}

		if alias, ok := phaseAliases[phaseName]; ok {
			phaseName = alias
		}
		if parts[0] == "Pipeline" && len(parts) == 2 && parts[1] == "Teardown" {
			phaseName = "Teardown"
			subName = "Cleanup"
		}
		if parts[0] == "Pipeline" && len(parts) == 2 && parts[1] == "Setup" {
			phaseName = "Setup"
			subName = "Station"
		}

		p := phaseMap[phaseName]
		if p == nil {
			p = &reportPhase{Name: phaseName}
			phaseMap[phaseName] = p
			phaseOrder = append(phaseOrder, phaseName)
		}

		found := false
		for i := range p.SubGroups {
			if p.SubGroups[i].Name == subName {
				p.SubGroups[i].Tests = append(p.SubGroups[i].Tests, t)
				found = true
				break
			}
		}
		if !found {
			p.SubGroups = append(p.SubGroups, reportSubGroup{Name: subName, Tests: []TestResult{t}})
		}
	}

	// Compute verdicts
	for _, p := range phaseMap {
		pVerdict := "PASS"
		for i := range p.SubGroups {
			sg := &p.SubGroups[i]
			sgVerdict := "PASS"
			for _, t := range sg.Tests {
				if t.Verdict == "FAIL" {
					sgVerdict = "FAIL"
				} else if t.Verdict == "SKIP" && sgVerdict == "PASS" {
					sgVerdict = "SKIP"
				}
			}
			sg.Verdict = sgVerdict
			if sgVerdict == "FAIL" {
				pVerdict = "FAIL"
			} else if sgVerdict == "SKIP" && pVerdict == "PASS" {
				pVerdict = "SKIP"
			}
		}
		if len(p.SubGroups) == 0 {
			pVerdict = "SKIP"
		}
		p.Verdict = pVerdict
	}

	var ordered []reportPhase
	for _, name := range phaseOrder {
		p, ok := phaseMap[name]
		if !ok {
			continue
		}
		// Remove empty sub-groups
		var nonEmpty []reportSubGroup
		for _, sg := range p.SubGroups {
			if len(sg.Tests) > 0 {
				nonEmpty = append(nonEmpty, sg)
			}
		}
		p.SubGroups = nonEmpty
		if len(p.SubGroups) > 0 {
			ordered = append(ordered, *p)
		}
	}
	return ordered
}

func renderPipelineHTML(phases []reportPhase, manifest RunManifest, results FCTResults) string {
	var b strings.Builder
	e := html.EscapeString

	totalP, totalF, totalS := manifest.Passed, manifest.Failed, manifest.Skipped
	total := totalP + totalF + totalS
	verdict := manifest.Overall
	ts, _ := time.Parse(time.RFC3339, manifest.Timestamp)
	tsDisplay := ts.Format("2006-01-02 15:04 UTC")

	b.WriteString(`<!DOCTYPE html><html><head><meta charset="utf-8">
<title>omi-1 Pipeline Report — ` + e(manifest.RunID) + `</title>
<meta name="viewport" content="width=device-width, initial-scale=1">
<style>
*{margin:0;padding:0;box-sizing:border-box}
body{font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,sans-serif;background:#fafafa;color:#333;padding:20px;max-width:1000px;margin:0 auto}
h1{font-size:1.3rem;font-weight:600;margin-bottom:2px}
.sub{color:#888;font-size:.82rem;margin-bottom:16px}
.verdict-bar{padding:12px 16px;border-radius:6px;margin-bottom:16px;display:flex;align-items:center;gap:10px}
.verdict-bar.PASS{background:#e8f5e9;border:1px solid #a5d6a7}
.verdict-bar.FAIL{background:#fce4ec;border:1px solid #ef9a9a}
.verdict-bar .icon{font-size:1.6rem}
.verdict-bar .txt{font-weight:600;font-size:1rem}
.verdict-bar .detail{color:#666;font-size:.8rem}
.stats{display:flex;gap:10px;margin-bottom:16px;flex-wrap:wrap}
.stat{background:#fff;border:1px solid #e0e0e0;border-radius:6px;padding:10px 14px;flex:1;min-width:100px}
.stat .v{font-size:1.3rem;font-weight:700}
.stat .v.p{color:#2e7d32} .stat .v.f{color:#c62828} .stat .v.s{color:#f57f17}
.stat .l{color:#888;font-size:.7rem;text-transform:uppercase;letter-spacing:.04em}
.pipeline-flow{display:flex;gap:6px;margin-bottom:18px;align-items:center;flex-wrap:wrap}
.chip{padding:6px 12px;border-radius:5px;font-size:.78rem;font-weight:600;display:flex;align-items:center;gap:5px}
.chip.PASS{background:#e8f5e9;border:1px solid #a5d6a7;color:#2e7d32}
.chip.FAIL{background:#fce4ec;border:1px solid #ef9a9a;color:#c62828}
.chip.SKIP{background:#fff8e1;border:1px solid #ffe082;color:#f57f17}
.arrow{color:#bbb;font-size:1.1rem}
.phase{margin-bottom:12px;border:1px solid #e0e0e0;border-radius:6px;overflow:hidden;background:#fff}
.phase-hdr{display:flex;align-items:center;padding:10px 14px;cursor:pointer;user-select:none;gap:8px;font-weight:600;font-size:.88rem}
.phase-hdr:hover{background:#f5f5f5}
.phase-hdr .toggle{font-size:.7rem;color:#999;transition:transform .15s}
.phase-hdr.collapsed .toggle{transform:rotate(-90deg)}
.phase-hdr .badge{margin-left:auto;font-size:.72rem;padding:2px 8px;border-radius:3px;font-weight:600}
.badge.PASS{background:#e8f5e9;color:#2e7d32} .badge.FAIL{background:#fce4ec;color:#c62828} .badge.SKIP{background:#fff8e1;color:#f57f17}
.phase-body{border-top:1px solid #eee}
.phase-body.hidden{display:none}
.sg-hdr{display:flex;align-items:center;padding:6px 14px 6px 28px;cursor:pointer;user-select:none;gap:6px;font-size:.82rem;font-weight:600;color:#555;background:#f9f9f9;border-bottom:1px solid #eee}
.sg-hdr:hover{background:#f0f0f0}
.sg-hdr .toggle{font-size:.6rem;color:#aaa;transition:transform .15s}
.sg-hdr.collapsed .toggle{transform:rotate(-90deg)}
.sg-hdr .cnt{margin-left:auto;color:#999;font-size:.72rem;font-weight:400}
.sg-body{border-bottom:1px solid #f0f0f0}
.sg-body.hidden{display:none}
.tr{display:flex;align-items:center;padding:4px 14px 4px 42px;border-bottom:1px solid #f5f5f5;font-size:.78rem;min-height:28px}
.tr:hover{background:#fafafa}
.tr .id{flex:1;font-family:'SF Mono','Fira Code',monospace;font-size:.74rem;color:#444}
.tr .meas{width:80px;text-align:right;font-family:monospace;font-size:.72rem;color:#555}
.tr .lim{width:90px;text-align:right;font-family:monospace;font-size:.68rem;color:#999}
.tr .unit{width:45px;font-size:.68rem;color:#999;padding-left:4px}
.tr .vrd{width:48px;text-align:center;font-weight:600;border-radius:3px;padding:1px 5px;font-size:.68rem}
.tr .vrd.PASS{background:#e8f5e9;color:#2e7d32} .tr .vrd.FAIL{background:#fce4ec;color:#c62828} .tr .vrd.SKIP{background:#fff8e1;color:#f57f17}
.tr .det{color:#888;font-size:.68rem;padding-left:6px;max-width:220px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.meta{margin-top:16px;background:#fff;border:1px solid #e0e0e0;border-radius:6px;overflow:hidden}
.meta td{padding:5px 12px;border-bottom:1px solid #f0f0f0;font-size:.8rem}
.meta td:first-child{color:#888;width:130px;background:#fafafa}
.footer{margin-top:20px;text-align:center;color:#aaa;font-size:.7rem}
</style>
</head>
<body>
`)

	b.WriteString(`<h1>omi-1 Manufacturing Pipeline</h1>`)
	b.WriteString(`<div class="sub">` + e(manifest.RunID) + ` &middot; ` + tsDisplay + ` &middot; ` + e(manifest.Board) + `</div>`)

	// Verdict banner
	verdictIcon := "&#x2713;"
	verdictMsg := "ALL PHASES PASSED"
	if verdict == "FAIL" {
		verdictIcon = "&#x2717;"
		verdictMsg = "Pipeline stopped on failure"
	}
	b.WriteString(`<div class="verdict-bar ` + verdict + `"><span class="icon">` + verdictIcon + `</span><div><div class="txt">` + verdict + ` — ` + verdictMsg + `</div></div></div>`)

	// Stats
	b.WriteString(`<div class="stats">`)
	b.WriteString(fmt.Sprintf(`<div class="stat"><div class="v p">%d</div><div class="l">Passed</div></div>`, totalP))
	b.WriteString(fmt.Sprintf(`<div class="stat"><div class="v f">%d</div><div class="l">Failed</div></div>`, totalF))
	b.WriteString(fmt.Sprintf(`<div class="stat"><div class="v s">%d</div><div class="l">Skipped</div></div>`, totalS))
	b.WriteString(fmt.Sprintf(`<div class="stat"><div class="v">%d</div><div class="l">Total</div></div>`, total))
	dur := time.Duration(manifest.ElapsedS * float64(time.Second))
	b.WriteString(fmt.Sprintf(`<div class="stat"><div class="v">%dm %ds</div><div class="l">Duration</div></div>`, int(dur.Minutes()), int(dur.Seconds())%60))
	b.WriteString(`</div>`)

	// Pipeline flow chips
	b.WriteString(`<div class="pipeline-flow">`)
	for i, p := range phases {
		if i > 0 {
			b.WriteString(`<span class="arrow">&rarr;</span>`)
		}
		icon := "&#x2713;"
		if p.Verdict == "FAIL" {
			icon = "&#x2717;"
		} else if p.Verdict == "SKIP" {
			icon = "&#x2014;"
		}
		b.WriteString(`<span class="chip ` + p.Verdict + `">` + icon + ` ` + e(p.Name) + `</span>`)
	}
	b.WriteString(`</div>`)

	// Phase sections with nested sub-groups
	for _, p := range phases {
		collapsed := p.Verdict == "PASS" || p.Verdict == "SKIP"
		collClass := ""
		bodyHidden := ""
		if collapsed {
			collClass = " collapsed"
			bodyHidden = " hidden"
		}

		testCount := 0
		for _, sg := range p.SubGroups {
			testCount += len(sg.Tests)
		}

		b.WriteString(`<div class="phase">`)
		b.WriteString(`<div class="phase-hdr` + collClass + `" onclick="toggle(this)">`)
		b.WriteString(`<span class="toggle">&#9660;</span>`)
		b.WriteString(e(p.Name))
		b.WriteString(fmt.Sprintf(` <span style="color:#999;font-weight:400;font-size:.75rem">(%d tests)</span>`, testCount))
		b.WriteString(`<span class="badge ` + p.Verdict + `">` + p.Verdict + `</span>`)
		b.WriteString(`</div>`)

		b.WriteString(`<div class="phase-body` + bodyHidden + `">`)
		for _, sg := range p.SubGroups {
			sgCollapsed := sg.Verdict == "PASS"
			sgCollClass := ""
			sgBodyHidden := ""
			if sgCollapsed {
				sgCollClass = " collapsed"
				sgBodyHidden = " hidden"
			}

			b.WriteString(`<div class="sg-hdr` + sgCollClass + `" onclick="toggle(this)">`)
			b.WriteString(`<span class="toggle">&#9660;</span>`)
			b.WriteString(e(sg.Name))
			b.WriteString(fmt.Sprintf(`<span class="cnt">%d</span>`, len(sg.Tests)))
			b.WriteString(`<span class="badge ` + sg.Verdict + `" style="font-size:.68rem;padding:1px 6px">` + sg.Verdict + `</span>`)
			b.WriteString(`</div>`)

			b.WriteString(`<div class="sg-body` + sgBodyHidden + `">`)
			for _, t := range sg.Tests {
				limits := ""
				lo := fmt.Sprintf("%v", t.LowerLimit)
				hi := fmt.Sprintf("%v", t.UpperLimit)
				if lo != "" && hi != "" && lo != "<nil>" && hi != "<nil>" {
					limits = "[" + lo + "–" + hi + "]"
				}
				meas := fmt.Sprintf("%v", t.Measured)
				if meas == "<nil>" {
					meas = ""
				}
				b.WriteString(`<div class="tr">`)
				b.WriteString(`<span class="id">` + e(t.TestID) + `</span>`)
				b.WriteString(`<span class="meas">` + e(meas) + `</span>`)
				b.WriteString(`<span class="lim">` + e(limits) + `</span>`)
				b.WriteString(`<span class="unit">` + e(t.Units) + `</span>`)
				b.WriteString(`<span class="vrd ` + t.Verdict + `">` + t.Verdict + `</span>`)
				b.WriteString(`<span class="det" title="` + e(t.Detail) + `">` + e(t.Detail) + `</span>`)
				b.WriteString(`</div>`)
			}
			b.WriteString(`</div>`)
		}
		b.WriteString(`</div></div>`)
	}

	// Metadata
	b.WriteString(`<div class="meta"><table width="100%" cellspacing="0">`)
	metaRows := [][2]string{
		{"Run ID", manifest.RunID},
		{"Serial", manifest.SerialNumber},
		{"Board", manifest.Board},
		{"Station", manifest.Host + " (" + manifest.Location + ")"},
		{"Operator", manifest.Operator},
		{"Program", manifest.ProgramVer},
		{"Station SW", manifest.StationVer},
		{"Release", manifest.ReleaseVersion},
	}
	for _, r := range metaRows {
		b.WriteString(`<tr><td>` + e(r[0]) + `</td><td>` + e(r[1]) + `</td></tr>`)
	}
	b.WriteString(`</table></div>`)

	b.WriteString(`<div class="footer">omi-test-station ` + e(manifest.StationVer) + ` &middot; Pipeline report generated ` + time.Now().UTC().Format("2006-01-02 15:04 UTC") + `</div>`)

	b.WriteString(`
<script>
function toggle(el){
  el.classList.toggle('collapsed');
  var body=el.nextElementSibling;
  if(body)body.classList.toggle('hidden');
}
</script>
</body></html>`)

	return b.String()
}

func GenerateWATSReport(runDir string) {
	anfCLI, err := exec.LookPath("anandfactory")
	if err != nil {
		fmt.Fprintf(os.Stderr, "  WATS report: anandfactory CLI not found (skipped)\n")
		return
	}

	cmd := exec.Command(anfCLI, "reports", "render", runDir)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "  WARNING: WATS render failed: %v\n", err)
		return
	}

	reportPath := filepath.Join(runDir, "report.html")
	if _, err := os.Stat(reportPath); err != nil {
		return
	}

	if err := nestWATSReport(reportPath); err != nil {
		fmt.Fprintf(os.Stderr, "  WARNING: WATS nesting: %v\n", err)
	}
}

func nestWATSReport(reportPath string) error {
	data, err := os.ReadFile(reportPath)
	if err != nil {
		return err
	}
	htmlStr := string(data)

	marker := "SAMPLE_DATA = "
	idx := strings.Index(htmlStr, marker)
	if idx < 0 {
		return fmt.Errorf("SAMPLE_DATA not found")
	}
	jsonStart := idx + len(marker)

	depth := 0
	inStr := false
	esc := false
	jsonEnd := jsonStart
	for i := jsonStart; i < len(htmlStr); i++ {
		c := htmlStr[i]
		if esc {
			esc = false
			continue
		}
		if c == '\\' {
			esc = true
			continue
		}
		if c == '"' {
			inStr = !inStr
			continue
		}
		if inStr {
			continue
		}
		if c == '{' {
			depth++
		} else if c == '}' {
			depth--
			if depth == 0 {
				jsonEnd = i + 1
				break
			}
		}
	}

	var reportData map[string]interface{}
	if err := json.Unmarshal([]byte(htmlStr[jsonStart:jsonEnd]), &reportData); err != nil {
		return fmt.Errorf("parse report data: %w", err)
	}

	stepGroups, ok := reportData["stepGroups"].([]interface{})
	if !ok || len(stepGroups) == 0 {
		return nil
	}

	modified := false
	for _, sgRaw := range stepGroups {
		sg, ok := sgRaw.(map[string]interface{})
		if !ok {
			continue
		}
		stepsRaw, ok := sg["steps"].([]interface{})
		if !ok {
			continue
		}

		hasSep := false
		for _, sRaw := range stepsRaw {
			s, ok := sRaw.(map[string]interface{})
			if !ok {
				continue
			}
			name, _ := s["name"].(string)
			if strings.Contains(name, " > ") {
				hasSep = true
				break
			}
		}
		if !hasSep {
			continue
		}

		sg["steps"] = nestWATSSteps(stepsRaw)
		modified = true
	}

	if !modified {
		return nil
	}

	newJSON, err := json.Marshal(reportData)
	if err != nil {
		return err
	}

	newHTML := htmlStr[:jsonStart] + string(newJSON) + htmlStr[jsonEnd:]
	return os.WriteFile(reportPath, []byte(newHTML), 0644)
}

func nestWATSSteps(steps []interface{}) []interface{} {
	phaseOrder := []string{"Setup", "Provision", "FCT", "System", "Flash Golden", "Teardown"}
	phaseAliases := map[string]string{
		"Pipeline > Setup":    "Setup",
		"Pipeline > Teardown": "Teardown",
	}

	type phaseEntry struct {
		name     string
		children []interface{}
	}
	phases := map[string]*phaseEntry{}
	var phaseList []string

	for _, sRaw := range steps {
		s, ok := sRaw.(map[string]interface{})
		if !ok {
			continue
		}
		name, _ := s["name"].(string)

		ph := name
		if alias, ok := phaseAliases[name]; ok {
			ph = alias
		} else if parts := strings.SplitN(name, " > ", 2); len(parts) == 2 {
			ph = parts[0]
		}

		if _, exists := phases[ph]; !exists {
			phases[ph] = &phaseEntry{name: ph}
			phaseList = append(phaseList, ph)
		}
		phases[ph].children = append(phases[ph].children, s)
	}

	var ordered []string
	for _, ph := range phaseOrder {
		if _, exists := phases[ph]; exists {
			ordered = append(ordered, ph)
		}
	}
	for _, ph := range phaseList {
		found := false
		for _, o := range ordered {
			if o == ph {
				found = true
				break
			}
		}
		if !found {
			ordered = append(ordered, ph)
		}
	}

	var result []interface{}
	for _, ph := range ordered {
		pe := phases[ph]
		if len(pe.children) == 1 {
			child := pe.children[0].(map[string]interface{})
			renamed := copyMap(child)
			renamed["name"] = ph
			result = append(result, renamed)
			continue
		}

		worst := "Passed"
		totalTime := 0.0
		startDT := ""
		renamed := make([]interface{}, 0, len(pe.children))
		for _, cRaw := range pe.children {
			c := cRaw.(map[string]interface{})
			st, _ := c["status"].(string)
			if st == "Failed" {
				worst = "Failed"
			} else if st == "Skipped" && worst == "Passed" {
				worst = "Skipped"
			}
			if t, ok := c["stepTime"].(string); ok {
				var v float64
				fmt.Sscanf(t, "%f", &v)
				totalTime += v
			}
			if startDT == "" {
				if dt, ok := c["startDateTime"].(string); ok {
					startDT = dt
				}
			}

			rc := copyMap(c)
			cName, _ := c["name"].(string)
			if parts := strings.SplitN(cName, " > ", 2); len(parts) == 2 {
				rc["name"] = parts[1]
			} else if alias, ok := phaseAliases[cName]; ok {
				rc["name"] = alias
			}
			renamed = append(renamed, rc)
		}

		parent := map[string]interface{}{
			"name":          ph,
			"type":          "SequenceCall",
			"stepTime":      fmt.Sprintf("%.1f", totalTime),
			"status":        worst,
			"startDateTime": startDT,
			"children":      renamed,
		}
		result = append(result, parent)
	}

	return result
}

func copyMap(m map[string]interface{}) map[string]interface{} {
	cp := make(map[string]interface{}, len(m))
	for k, v := range m {
		cp[k] = v
	}
	return cp
}
