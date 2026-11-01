package reportstore

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/xt-line/polyforge-kit/test-platform/e2e-platform/internal/testtarget"
)

func newStore(t *testing.T) *Store {
	t.Helper()
	store, err := New(filepath.Join(t.TempDir(), "jobs"))
	if err != nil {
		t.Fatalf("new store: %v", err)
	}
	return store
}

func sampleReport(id string) testtarget.Report {
	finished := time.Now().UTC()
	return testtarget.Report{
		Version:    1,
		JobID:      id,
		TargetID:   "macos-electron",
		PluginID:   "macos-electron",
		State:      testtarget.StateSucceeded,
		Artifact:   testtarget.ReportArtifact{SHA256: "abc", SizeBytes: 10},
		StartedAt:  finished.Add(-time.Second),
		FinishedAt: &finished,
		DurationMS: 1000,
		Summary:    testtarget.ReportSummary{Passed: 3},
		Assertions: []testtarget.AssertionResult{{Name: "window_visible", Status: "passed"}},
	}
}

func TestSaveAndGet(t *testing.T) {
	store := newStore(t)
	report := sampleReport("job-rep001")
	if err := store.Save(report); err != nil {
		t.Fatalf("save: %v", err)
	}
	got, err := store.Get("job-rep001")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.JobID != report.JobID || got.Summary.Passed != 3 {
		t.Fatalf("round-trip mismatch: %+v", got)
	}
	path, err := store.ReportPath("job-rep001")
	if err != nil {
		t.Fatalf("report path: %v", err)
	}
	if filepath.Base(path) != "report.json" {
		t.Fatalf("unexpected report path: %s", path)
	}
}

func TestGetUnknownIsNotExist(t *testing.T) {
	store := newStore(t)
	_, err := store.Get("job-missing")
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected os.ErrNotExist, got %v", err)
	}
}

func TestSaveRejectsDuplicate(t *testing.T) {
	store := newStore(t)
	report := sampleReport("job-dup001")
	if err := store.Save(report); err != nil {
		t.Fatalf("save: %v", err)
	}
	if err := store.Save(report); err == nil {
		t.Fatal("expected duplicate report save to be rejected")
	}
}

func TestSaveRejectsInvalidID(t *testing.T) {
	store := newStore(t)
	report := sampleReport("../escape")
	if err := store.Save(report); err == nil {
		t.Fatal("expected invalid job id to be rejected")
	}
}
