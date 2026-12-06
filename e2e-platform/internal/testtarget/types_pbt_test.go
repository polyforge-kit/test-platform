package testtarget

import (
	"encoding/json"
	"testing"
	"time"

	"pgregory.net/rapid"
)

// Property: 任意 Report 经 JSON 编解码后保真（round-trip 保真）。
func TestPropertyReportJSONRoundTrip(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		original := drawReport(t)
		encoded, err := json.Marshal(original)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		var decoded Report
		if err := json.Unmarshal(encoded, &decoded); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		reencoded, err := json.Marshal(decoded)
		if err != nil {
			t.Fatalf("re-marshal: %v", err)
		}
		if string(encoded) != string(reencoded) {
			t.Fatalf("report changed across JSON round-trip:\n first=%s\nsecond=%s", encoded, reencoded)
		}
	})
}

// Property: 终态是吸收态。任意终态 State 恒为 Terminal，非终态恒不是。
func TestPropertyTerminalStatesAreAbsorbing(t *testing.T) {
	terminal := map[State]bool{
		StateSucceeded:   true,
		StateFailed:      true,
		StateInterrupted: true,
		StateRunning:     false,
	}
	rapid.Check(t, func(t *rapid.T) {
		state := rapid.SampledFrom([]State{
			StateRunning, StateSucceeded, StateFailed, StateInterrupted,
		}).Draw(t, "state")
		if state.Terminal() != terminal[state] {
			t.Fatalf("state %q terminal classification is inconsistent", state)
		}
	})
}

func drawReport(t *rapid.T) Report {
	states := []State{StateSucceeded, StateFailed, StateInterrupted}
	statuses := []string{"passed", "failed"}

	n := rapid.IntRange(0, 4).Draw(t, "assertion_count")
	assertions := make([]AssertionResult, 0, n)
	for i := 0; i < n; i++ {
		assertions = append(assertions, AssertionResult{
			Name:       rapid.StringMatching(`[a-z_]{1,16}`).Draw(t, "name"),
			Status:     rapid.SampledFrom(statuses).Draw(t, "status"),
			DurationMS: rapid.Int64Range(0, 1_000_000).Draw(t, "duration"),
			Message:    rapid.StringMatching(`[a-zA-Z0-9 ._-]{0,32}`).Draw(t, "message"),
		})
	}

	started := time.Unix(rapid.Int64Range(0, 4_000_000_000).Draw(t, "started"), 0).UTC()
	finished := started.Add(time.Duration(rapid.Int64Range(0, 1_000_000).Draw(t, "dur")) * time.Millisecond)

	var jobErr *JobError
	if rapid.Bool().Draw(t, "has_error") {
		jobErr = &JobError{
			Code:    rapid.SampledFrom([]string{ErrorTestFailed, ErrorInternal, ErrorInterrupted}).Draw(t, "code"),
			Message: rapid.StringMatching(`[a-zA-Z0-9 ._-]{0,48}`).Draw(t, "errmsg"),
		}
	}

	return Report{
		Version:  1,
		JobID:    "job-" + rapid.StringMatching(`[a-f0-9]{8}`).Draw(t, "jobid"),
		TargetID: rapid.StringMatching(`[a-z-]{1,16}`).Draw(t, "target"),
		PluginID: rapid.StringMatching(`[a-z-]{1,16}`).Draw(t, "plugin"),
		State:    rapid.SampledFrom(states).Draw(t, "state"),
		Artifact: ReportArtifact{
			SHA256:    rapid.StringMatching(`[a-f0-9]{64}`).Draw(t, "sha"),
			SizeBytes: rapid.Int64Range(0, 1<<40).Draw(t, "size"),
		},
		StartedAt:  started,
		FinishedAt: &finished,
		DurationMS: finished.Sub(started).Milliseconds(),
		Summary: ReportSummary{
			Passed: rapid.IntRange(0, 10).Draw(t, "passed"),
			Failed: rapid.IntRange(0, 10).Draw(t, "failed"),
			Errors: rapid.IntRange(0, 1).Draw(t, "errors"),
		},
		Assertions:     assertions,
		ScreenshotPath: rapid.StringMatching(`(/[a-z0-9]{1,8}){0,4}`).Draw(t, "screenshot"),
		Error:          jobErr,
	}
}
