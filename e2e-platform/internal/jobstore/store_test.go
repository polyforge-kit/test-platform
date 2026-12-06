package jobstore

import (
	"encoding/json"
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
	if !got.UpdatedAt.Equal(job.CreatedAt) {
		t.Fatalf("updated_at = %s, want created_at %s", got.UpdatedAt, job.CreatedAt)
	}
}

func TestSaveUpdatesTimestampOnlyForContentChanges(t *testing.T) {
	store := newStore(t)
	created := time.Date(2026, 11, 8, 8, 0, 0, 0, time.UTC)
	job := runningJob("job-updated01")
	job.CreatedAt = created
	job.StartedAt = &created
	if err := store.Create(job); err != nil {
		t.Fatalf("create: %v", err)
	}

	changedAt := created.Add(time.Minute)
	store.now = func() time.Time { return changedAt }
	stored, err := store.Get(job.JobID)
	if err != nil {
		t.Fatalf("get created: %v", err)
	}
	stored.Stage = testtarget.StageRunningTest
	if err := store.Save(stored); err != nil {
		t.Fatalf("save changed: %v", err)
	}
	changed, err := store.Get(job.JobID)
	if err != nil {
		t.Fatalf("get changed: %v", err)
	}
	if !changed.UpdatedAt.Equal(changedAt) {
		t.Fatalf("changed updated_at = %s, want %s", changed.UpdatedAt, changedAt)
	}

	store.now = func() time.Time { return changedAt.Add(time.Hour) }
	if err := store.Save(changed); err != nil {
		t.Fatalf("idempotent save: %v", err)
	}
	unchanged, err := store.Get(job.JobID)
	if err != nil {
		t.Fatalf("get idempotent: %v", err)
	}
	if !unchanged.UpdatedAt.Equal(changedAt) {
		t.Fatalf("idempotent save refreshed updated_at to %s", unchanged.UpdatedAt)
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

func TestRequestIDPersistsAndRecovers(t *testing.T) {
	root := filepath.Join(t.TempDir(), "jobs")
	store, err := New(root)
	if err != nil {
		t.Fatalf("new store: %v", err)
	}
	job := runningJob("job-request01")
	job.RequestID = "pipeline-123:test"
	job.InputDigest = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	if err := store.Create(job); err != nil {
		t.Fatalf("create: %v", err)
	}

	reopened, err := New(root)
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	got, err := reopened.FindByRequestID(job.RequestID)
	if err != nil {
		t.Fatalf("find after reopen: %v", err)
	}
	if got.JobID != job.JobID || got.InputDigest != job.InputDigest {
		t.Fatalf("recovered job = %+v", got)
	}
}

func TestCreateEnforcesRequestIDUniqueness(t *testing.T) {
	store := newStore(t)
	first := runningJob("job-request01")
	first.RequestID = "pipeline-123:test"
	first.InputDigest = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	if err := store.Create(first); err != nil {
		t.Fatalf("create first: %v", err)
	}
	second := runningJob("job-request02")
	second.RequestID = first.RequestID
	second.InputDigest = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	if err := store.Create(second); !errors.Is(err, testtarget.ErrRequestIDExists) {
		t.Fatalf("duplicate request id error = %v", err)
	}
}

func TestRequestIDLookupFailsClosedOnCorruptRecord(t *testing.T) {
	store := newStore(t)
	job := runningJob("job-request01")
	job.RequestID = "pipeline-123:test"
	job.InputDigest = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	if err := store.Create(job); err != nil {
		t.Fatalf("create: %v", err)
	}
	badDir := filepath.Join(store.Root(), "job-corrupt01")
	if err := os.MkdirAll(badDir, 0o700); err != nil {
		t.Fatalf("mkdir corrupt: %v", err)
	}
	if err := os.WriteFile(filepath.Join(badDir, "job.json"), []byte("{bad"), 0o600); err != nil {
		t.Fatalf("write corrupt: %v", err)
	}
	if _, err := store.FindByRequestID(job.RequestID); err == nil {
		t.Fatal("expected corrupt record to make request lookup fail closed")
	}
	other := runningJob("job-request02")
	other.RequestID = "pipeline-456:test"
	other.InputDigest = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	if err := store.Create(other); err == nil {
		t.Fatal("expected corrupt record to block request-id uniqueness decision")
	}
}

func TestCreateValidatesIdempotencyFields(t *testing.T) {
	store := newStore(t)
	badRequest := runningJob("job-request01")
	badRequest.RequestID = "bad/request"
	badRequest.InputDigest = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	if err := store.Create(badRequest); err == nil {
		t.Fatal("expected invalid request id")
	}
	badDigest := runningJob("job-request02")
	badDigest.RequestID = "pipeline-123:test"
	badDigest.InputDigest = "bad"
	if err := store.Create(badDigest); err == nil {
		t.Fatal("expected invalid input digest")
	}
}

func TestSaveRejectsIdempotencyMutation(t *testing.T) {
	store := newStore(t)
	job := runningJob("job-request01")
	job.RequestID = "pipeline-123:test"
	job.InputDigest = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	if err := store.Create(job); err != nil {
		t.Fatalf("create: %v", err)
	}
	job.RequestID = "pipeline-456:test"
	if err := store.Save(job); err == nil {
		t.Fatal("expected request id mutation to be rejected")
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

	interruptedAt := time.Now().UTC()
	interrupted, err := store.InterruptRunning(interruptedAt)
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
	if !got.UpdatedAt.Equal(interruptedAt) {
		t.Fatalf("interrupted updated_at = %s, want %s", got.UpdatedAt, interruptedAt)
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

func TestListReturnsHealthyJobsAndCorruptRecordIssues(t *testing.T) {
	store := newStore(t)
	if err := store.Create(runningJob("job-healthy01")); err != nil {
		t.Fatalf("create healthy: %v", err)
	}

	badDir := filepath.Join(store.Root(), "job-bad001")
	if err := os.MkdirAll(badDir, 0o700); err != nil {
		t.Fatalf("mkdir corrupt: %v", err)
	}
	if err := os.WriteFile(filepath.Join(badDir, "job.json"), []byte("{bad json"), 0o600); err != nil {
		t.Fatalf("write corrupt: %v", err)
	}

	missingDir := filepath.Join(store.Root(), "job-missing01")
	if err := os.MkdirAll(missingDir, 0o700); err != nil {
		t.Fatalf("mkdir missing: %v", err)
	}

	mismatchDir := filepath.Join(store.Root(), "job-mismatch01")
	if err := os.MkdirAll(mismatchDir, 0o700); err != nil {
		t.Fatalf("mkdir mismatch: %v", err)
	}
	mismatch, err := json.Marshal(runningJob("job-other01"))
	if err != nil {
		t.Fatalf("marshal mismatch: %v", err)
	}
	if err := os.WriteFile(filepath.Join(mismatchDir, "job.json"), mismatch, 0o600); err != nil {
		t.Fatalf("write mismatch: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(store.Root(), "not-a-job"), 0o700); err != nil {
		t.Fatalf("mkdir ignored: %v", err)
	}

	scan, err := store.List()
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(scan.Jobs) != 1 || scan.Jobs[0].JobID != "job-healthy01" {
		t.Fatalf("healthy jobs = %+v", scan.Jobs)
	}
	wantIDs := []string{"job-bad001", "job-mismatch01", "job-missing01"}
	if len(scan.Issues) != len(wantIDs) {
		t.Fatalf("issues = %+v, want %d", scan.Issues, len(wantIDs))
	}
	for i, issue := range scan.Issues {
		if issue.JobID != wantIDs[i] || issue.Code != testtarget.IssueCorruptJobRecord {
			t.Fatalf("issue[%d] = %+v", i, issue)
		}
		if issue.Path != filepath.Join(store.Root(), issue.JobID, "job.json") {
			t.Fatalf("issue[%d] path = %q", i, issue.Path)
		}
	}
}
