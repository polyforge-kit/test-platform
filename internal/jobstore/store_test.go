package jobstore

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

func runningJob(id string) testtarget.Job {
	now := time.Now().UTC()
	return testtarget.Job{
		Version:   1,
		JobID:     id,
		TargetID:  "macos-electron",
		PluginID:  "macos-electron",
		State:     testtarget.StateRunning,
		Stage:     testtarget.StagePreparing,
		CreatedAt: now,
		StartedAt: &now,
	}
}

func TestCreateGetRoundTrip(t *testing.T) {
	store := newStore(t)
	job := runningJob("job-abc123")
	if err := store.Create(job); err != nil {
		t.Fatalf("create: %v", err)
	}
	got, err := store.Get("job-abc123")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.JobID != job.JobID || got.State != testtarget.StateRunning {
		t.Fatalf("round-trip mismatch: %+v", got)
	}
}

func TestCreateRejectsNonRunning(t *testing.T) {
	store := newStore(t)
	job := runningJob("job-abc123")
	job.State = testtarget.StateSucceeded
	if err := store.Create(job); err == nil {
		t.Fatal("expected non-running create to be rejected")
	}
}

func TestCreateRejectsInvalidID(t *testing.T) {
	store := newStore(t)
	job := runningJob("../escape")
	if err := store.Create(job); err == nil {
		t.Fatal("expected invalid job id to be rejected")
	}
}

func TestGetUnknownIsNotExist(t *testing.T) {
	store := newStore(t)
	_, err := store.Get("job-missing")
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected os.ErrNotExist, got %v", err)
	}
}

func TestTerminalJobIsImmutable(t *testing.T) {
	store := newStore(t)
	job := runningJob("job-term01")
	if err := store.Create(job); err != nil {
		t.Fatalf("create: %v", err)
	}
	finished := time.Now().UTC()
	job.State = testtarget.StateSucceeded
	job.Stage = testtarget.StageFinished
	job.FinishedAt = &finished
	if err := store.Save(job); err != nil {
		t.Fatalf("save terminal: %v", err)
	}
	// 再次改动终态必须被拒绝。
	job.State = testtarget.StateFailed
	if err := store.Save(job); err == nil {
		t.Fatal("expected terminal job to be immutable")
	}
	// 重复保存完全相同的终态记录是允许的（幂等）。
	job.State = testtarget.StateSucceeded
	if err := store.Save(job); err != nil {
		t.Fatalf("idempotent terminal save: %v", err)
	}
}

func TestInterruptRunning(t *testing.T) {
	store := newStore(t)
	if err := store.Create(runningJob("job-run001")); err != nil {
		t.Fatalf("create running: %v", err)
	}
	done := runningJob("job-done01")
	if err := store.Create(done); err != nil {
		t.Fatalf("create done: %v", err)
	}
	finished := time.Now().UTC()
	done.State = testtarget.StateSucceeded
	done.Stage = testtarget.StageFinished
	done.FinishedAt = &finished
	if err := store.Save(done); err != nil {
		t.Fatalf("finish done: %v", err)
	}

	interrupted, err := store.InterruptRunning(time.Now().UTC())
	if err != nil {
		t.Fatalf("interrupt: %v", err)
	}
	if len(interrupted) != 1 || interrupted[0] != "job-run001" {
		t.Fatalf("expected only job-run001 interrupted, got %v", interrupted)
	}
	got, err := store.Get("job-run001")
	if err != nil {
		t.Fatalf("get interrupted: %v", err)
	}
	if got.State != testtarget.StateInterrupted || got.Error == nil || got.Error.Code != testtarget.ErrorInterrupted {
		t.Fatalf("interrupted job not recorded correctly: %+v", got)
	}
	if got.FinishedAt == nil {
		t.Fatal("interrupted job missing finished_at")
	}
	// 已完成的 job 不被触碰。
	stillDone, err := store.Get("job-done01")
	if err != nil {
		t.Fatalf("get done: %v", err)
	}
	if stillDone.State != testtarget.StateSucceeded {
		t.Fatalf("finished job was modified: %+v", stillDone)
	}
}

func TestReadCorruptRecord(t *testing.T) {
	store := newStore(t)
	dir := filepath.Join(store.Root(), "job-bad001")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "job.json"), []byte("{not json"), 0o600); err != nil {
		t.Fatalf("write corrupt: %v", err)
	}
	if _, err := store.Get("job-bad001"); err == nil {
		t.Fatal("expected corrupt record to fail decode")
	}
}
