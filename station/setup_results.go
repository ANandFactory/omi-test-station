package station

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

func boolVal(verdict string) int {
	if verdict == "PASS" {
		return 1
	}
	return 0
}

func SetupResult(testID, verdict, detail string, durationMs int) TestResult {
	return TestResult{
		TestID:     "setup_" + testID,
		Verdict:    verdict,
		Measured:   boolVal(verdict),
		LowerLimit: 1,
		UpperLimit: 1,
		Comparator: "EQ",
		Units:      "bool",
		DurationMs: durationMs,
		Detail:     detail,
		Group:      "Setup",
	}
}

func SetupMeasured(testID, verdict string, measured any, lower, upper any, units, detail string, durationMs int) TestResult {
	return TestResult{
		TestID:     "setup_" + testID,
		Verdict:    verdict,
		Measured:   measured,
		LowerLimit: lower,
		UpperLimit: upper,
		Comparator: "GELE",
		Units:      units,
		DurationMs: durationMs,
		Detail:     detail,
		Group:      "Setup",
	}
}

func VerifyResult(testID, verdict, detail string, durationMs int) TestResult {
	return TestResult{
		TestID:     "verify_" + testID,
		Verdict:    verdict,
		Measured:   boolVal(verdict),
		LowerLimit: 1,
		UpperLimit: 1,
		Comparator: "EQ",
		Units:      "bool",
		DurationMs: durationMs,
		Detail:     detail,
		Group:      "Verify",
	}
}

func VerifyMeasured(testID, verdict string, measured any, lower, upper any, units, detail string, durationMs int) TestResult {
	return TestResult{
		TestID:     "verify_" + testID,
		Verdict:    verdict,
		Measured:   measured,
		LowerLimit: lower,
		UpperLimit: upper,
		Comparator: "GELE",
		Units:      units,
		DurationMs: durationMs,
		Detail:     detail,
		Group:      "Verify",
	}
}

func TeardownResult(testID, verdict, detail string, durationMs int) TestResult {
	return TestResult{
		TestID:     "teardown_" + testID,
		Verdict:    verdict,
		Measured:   boolVal(verdict),
		LowerLimit: 1,
		UpperLimit: 1,
		Comparator: "EQ",
		Units:      "bool",
		DurationMs: durationMs,
		Detail:     detail,
		Group:      "Teardown",
	}
}

func TeardownMeasured(testID, verdict string, measured any, lower, upper any, units, detail string, durationMs int) TestResult {
	return TestResult{
		TestID:     "teardown_" + testID,
		Verdict:    verdict,
		Measured:   measured,
		LowerLimit: lower,
		UpperLimit: upper,
		Comparator: "GELE",
		Units:      units,
		DurationMs: durationMs,
		Detail:     detail,
		Group:      "Teardown",
	}
}

func InjectResultsIntoRun(runDir string, prefix []TestResult, suffix []TestResult, phaseID string) error {
	resultsFile := filepath.Join(runDir, phaseID+"_results.json")
	if phaseID == "fct" {
		resultsFile = filepath.Join(runDir, "fct_results.json")
	}

	data, err := os.ReadFile(resultsFile)
	if err != nil {
		return fmt.Errorf("read results: %w", err)
	}

	var doc FCTResults
	if err := json.Unmarshal(data, &doc); err != nil {
		return fmt.Errorf("parse results: %w", err)
	}

	var merged []TestResult
	merged = append(merged, prefix...)
	merged = append(merged, doc.Results...)
	merged = append(merged, suffix...)

	doc.Results = merged
	doc.Summary = FCTSummary{Total: len(merged)}
	for _, r := range merged {
		switch r.Verdict {
		case "PASS":
			doc.Summary.Pass++
		case "FAIL":
			doc.Summary.Fail++
		case "SKIP":
			doc.Summary.Skip++
		}
	}
	if doc.Summary.Fail > 0 {
		doc.Summary.Verdict = "FAIL"
	} else {
		doc.Summary.Verdict = "PASS"
	}

	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal: %w", err)
	}
	return os.WriteFile(resultsFile, out, 0644)
}
