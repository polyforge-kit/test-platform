package platform

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/xt-line/polyforge-kit/test-platform/e2e-platform/internal/artifactinput"
	"github.com/xt-line/polyforge-kit/test-platform/e2e-platform/internal/jobstore"
	"github.com/xt-line/polyforge-kit/test-platform/e2e-platform/internal/reportstore"
	"github.com/xt-line/polyforge-kit/test-platform/e2e-platform/internal/testtarget"
)

// scriptPlugin 是可编程 fake：由 run 字段决定返回什么断言和错误。
type scriptPlugin struct {
	id  string
	run func(ctx context.Context, req testtarget.Request) (testtarget.Result, error)
}

func (p scriptPlugin) ID() string                     { return p.id }
func (p scriptPlugin) Validate(json.RawMessage) error { return nil }
func (p scriptPlugin) Run(ctx context.Context, req testtarget.Request) (testtarget.Result, error) {
	return p.run(ctx, req)
}

type singleResolver struct {
	plugin testtarget.Plugin
}

func (r singleResolver) Resolve(id string) (testtarget.Plugin, error) {
	if r.plugin != nil && id == r.plugin.ID() {
		return r.plugin, nil
	}
	return nil, testtarget.ErrPluginNotFound
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

type harness struct {
	service *Service
	jobs    *jobstore.Store
	reports *reportstore.Store
	source  string
	sha     string
}

func newHarness(t *testing.T, plugin testtarget.Plugin) *harness {
	t.Helper()
	root := t.TempDir()
	jobs, err := jobstore.New(filepath.Join(root, "jobs"))
	if err != nil {
		t.Fatalf("jobstore: %v", err)
	}
	reports, err := reportstore.New(jobs.Root())
	if err != nil {
		t.Fatalf("reportstore: %v", err)
	}
	payload := []byte("fake-artifact-bytes")
	source := filepath.Join(root, "artifact.bin")
	if err := os.WriteFile(source, payload, 0o600); err != nil {
		t.Fatalf("write artifact: %v", err)
	}
	target := testtarget.Target{ID: "macos-electron", Plugin: plugin.ID(), Settings: json.RawMessage(`{}`)}
	service, err := NewService(
		[]testtarget.Target{target},
		jobs,
		reports,
		artifactinput.New(),
		singleResolver{plugin: plugin},
		Options{RunTimeout: 10 * time.Second},
	)
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	return &harness{service: service, jobs: jobs, reports: reports, source: source, sha: sha256Hex(payload)}
}

func waitForService(t *testing.T, s *Service) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.Wait(ctx); err != nil {
		t.Fatalf("service did not settle: %v", err)
	}
}

func startRequest(h *harness, requestID string) testtarget.StartRequest {
	return testtarget.StartRequest{
		RequestID:      requestID,
		TargetID:       "macos-electron",
		ArtifactPath:   h.source,
		ArtifactSHA256: h.sha,
	}
}

func codeOf(t *testing.T, err error) string {
	t.Helper()
	var coded testtarget.CodedError
	if !errors.As(err, &coded) {
		t.Fatalf("error is not coded: %v", err)
	}
	return coded.ErrorCode()
}

func passingPlugin() scriptPlugin {
	return scriptPlugin{id: "macos-electron", run: func(_ context.Context, _ testtarget.Request) (testtarget.Result, error) {
		return testtarget.Result{
			Assertions: []testtarget.AssertionResult{
				{Name: "window_visible", Status: "passed"},
				{Name: "title_and_text", Status: "passed"},
			},
			ScreenshotPath: "/tmp/shot.png",
		}, nil
	}}
}

func TestStartSuccess(t *testing.T) {
	h := newHarness(t, passingPlugin())
	started, err := h.service.Start(context.Background(), startRequest(h, ""))
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	job := started.Job
	if job.State != testtarget.StateRunning {
		t.Fatalf("expected running on return, got %s", job.State)
	}
	waitForService(t, h.service)

	status, err := h.service.Status(context.Background(), job.JobID)
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if status.State != testtarget.StateSucceeded || status.Stage != testtarget.StageFinished {
		t.Fatalf("expected succeeded/finished, got %s/%s", status.State, status.Stage)
	}
	report, path, err := h.service.Report(context.Background(), job.JobID)
	if err != nil {
		t.Fatalf("report: %v", err)
	}
	if report.Summary.Passed != 2 || report.Summary.Failed != 0 {
		t.Fatalf("unexpected summary: %+v", report.Summary)
	}
	if filepath.Base(path) != "report.json" {
		t.Fatalf("unexpected report path: %s", path)
	}
}

func TestStartBusyRejectsSecond(t *testing.T) {
	block := make(chan struct{})
	plugin := scriptPlugin{id: "macos-electron", run: func(_ context.Context, _ testtarget.Request) (testtarget.Result, error) {
		<-block
		return testtarget.Result{Assertions: []testtarget.AssertionResult{{Name: "ok", Status: "passed"}}}, nil
	}}
	h := newHarness(t, plugin)
	first, err := h.service.Start(context.Background(), startRequest(h, ""))
	if err != nil {
		t.Fatalf("first start: %v", err)
	}
	_, err = h.service.Start(context.Background(), startRequest(h, ""))
	if err == nil || codeOf(t, err) != testtarget.ErrorTestBusy {
		t.Fatalf("expected test_busy, got %v", err)
	}
	if !strings.Contains(err.Error(), "active_job_id="+first.Job.JobID) {
		t.Fatalf("busy error does not identify active job: %v", err)
	}
	close(block)
	waitForService(t, h.service)
	// 释放后应能再次启动。
	if _, err := h.service.Start(context.Background(), startRequest(h, "")); err != nil {
		t.Fatalf("restart after release: %v", err)
	}
	waitForService(t, h.service)
}

func TestStartRequestIDReusesExistingJob(t *testing.T) {
	block := make(chan struct{})
	plugin := scriptPlugin{id: "macos-electron", run: func(_ context.Context, _ testtarget.Request) (testtarget.Result, error) {
		<-block
		return testtarget.Result{Assertions: []testtarget.AssertionResult{{Name: "ok", Status: "passed"}}}, nil
	}}
	h := newHarness(t, plugin)
	request := startRequest(h, "pipeline-123:test")
	first, err := h.service.Start(context.Background(), request)
	if err != nil {
		t.Fatalf("first start: %v", err)
	}
	request.TargetID = " macos-electron "
	request.ArtifactPath = filepath.Join(filepath.Dir(h.source), ".", filepath.Base(h.source))
	request.ArtifactSHA256 = strings.ToUpper(h.sha)
	second, err := h.service.Start(context.Background(), request)
	if err != nil {
		t.Fatalf("idempotent start: %v", err)
	}
	if !second.Reused || second.Job.JobID != first.Job.JobID {
		t.Fatalf("idempotent result = %+v, first = %+v", second, first)
	}
	close(block)
	waitForService(t, h.service)

	third, err := h.service.Start(context.Background(), request)
	if err != nil {
		t.Fatalf("terminal idempotent start: %v", err)
	}
	if !third.Reused || third.Job.JobID != first.Job.JobID || third.Job.State != testtarget.StateSucceeded {
		t.Fatalf("terminal idempotent result = %+v", third)
	}
}

func TestStartRequestIDConflict(t *testing.T) {
	h := newHarness(t, passingPlugin())
	request := startRequest(h, "pipeline-456:test")
	if _, err := h.service.Start(context.Background(), request); err != nil {
		t.Fatalf("first start: %v", err)
	}
	waitForService(t, h.service)
	request.ArtifactPath = filepath.Join(filepath.Dir(h.source), "different.bin")
	_, err := h.service.Start(context.Background(), request)
	if err == nil || codeOf(t, err) != testtarget.ErrorIdempotencyConflict {
		t.Fatalf("expected idempotency_conflict, got %v", err)
	}
}

func TestConcurrentStartRequestIDCreatesOneJob(t *testing.T) {
	block := make(chan struct{})
	plugin := scriptPlugin{id: "macos-electron", run: func(_ context.Context, _ testtarget.Request) (testtarget.Result, error) {
		<-block
		return testtarget.Result{Assertions: []testtarget.AssertionResult{{Name: "ok", Status: "passed"}}}, nil
	}}
	h := newHarness(t, plugin)
	request := startRequest(h, "pipeline-concurrent:test")
	const callers = 8
	results := make(chan testtarget.StartResult, callers)
	errors := make(chan error, callers)
	var wg sync.WaitGroup
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, err := h.service.Start(context.Background(), request)
			if err != nil {
				errors <- err
				return
			}
			results <- result
		}()
	}
	wg.Wait()
	close(block)
	close(results)
	close(errors)
	for err := range errors {
		t.Fatalf("concurrent start: %v", err)
	}
	jobID := ""
	created := 0
	for result := range results {
		if jobID == "" {
			jobID = result.Job.JobID
		}
		if result.Job.JobID != jobID {
			t.Fatalf("concurrent request created multiple jobs: %q and %q", jobID, result.Job.JobID)
		}
		if !result.Reused {
			created++
		}
	}
	if created != 1 {
		t.Fatalf("new results = %d, want 1", created)
	}
	waitForService(t, h.service)
}

func TestStartValidatesRequestID(t *testing.T) {
	h := newHarness(t, passingPlugin())
	for _, requestID := range []string{"bad/request", strings.Repeat("a", 129), ":bad", " pipeline:test "} {
		request := startRequest(h, requestID)
		if _, err := h.service.Start(context.Background(), request); err == nil || codeOf(t, err) != testtarget.ErrorInvalidArgument {
			t.Fatalf("request_id %q: expected invalid_argument, got %v", requestID, err)
		}
	}
}

func TestStartUnknownTarget(t *testing.T) {
	h := newHarness(t, passingPlugin())
	request := startRequest(h, "")
	request.TargetID = "ios"
	_, err := h.service.Start(context.Background(), request)
	if err == nil || codeOf(t, err) != testtarget.ErrorInvalidTarget {
		t.Fatalf("expected invalid_target, got %v", err)
	}
}

func TestStartChecksumMismatchDoesNotCreateJob(t *testing.T) {
	h := newHarness(t, passingPlugin())
	request := startRequest(h, "")
	request.ArtifactSHA256 = sha256Hex([]byte("other"))
	_, err := h.service.Start(context.Background(), request)
	if err == nil || codeOf(t, err) != testtarget.ErrorArtifactChecksumMismatch {
		t.Fatalf("expected artifact_checksum_mismatch, got %v", err)
	}
	// 没有 job 被创建，仍能再次 Start。
	if _, err := h.service.Start(context.Background(), startRequest(h, "")); err != nil {
		t.Fatalf("expected slot free after rejected start, got %v", err)
	}
	waitForService(t, h.service)
}

func TestAssertionFailureBecomesFailed(t *testing.T) {
	plugin := scriptPlugin{id: "macos-electron", run: func(_ context.Context, _ testtarget.Request) (testtarget.Result, error) {
		return testtarget.Result{Assertions: []testtarget.AssertionResult{
			{Name: "window_visible", Status: "passed"},
			{Name: "title_and_text", Status: "failed", Message: "title mismatch"},
		}}, nil
	}}
	h := newHarness(t, plugin)
	started, err := h.service.Start(context.Background(), startRequest(h, ""))
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	job := started.Job
	waitForService(t, h.service)
	status, err := h.service.Status(context.Background(), job.JobID)
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if status.State != testtarget.StateFailed {
		t.Fatalf("expected failed, got %s", status.State)
	}
	// 报告仍保存了已执行断言。
	report, _, err := h.service.Report(context.Background(), job.JobID)
	if err != nil {
		t.Fatalf("report: %v", err)
	}
	if report.Summary.Passed != 1 || report.Summary.Failed != 1 {
		t.Fatalf("unexpected summary: %+v", report.Summary)
	}
}

func TestPluginExecutionErrorBecomesFailed(t *testing.T) {
	plugin := scriptPlugin{id: "macos-electron", run: func(_ context.Context, _ testtarget.Request) (testtarget.Result, error) {
		return testtarget.Result{}, &testtarget.TestError{Code: testtarget.ErrorPrerequisiteMissing, Message: "node missing"}
	}}
	h := newHarness(t, plugin)
	started, err := h.service.Start(context.Background(), startRequest(h, ""))
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	job := started.Job
	waitForService(t, h.service)
	status, err := h.service.Status(context.Background(), job.JobID)
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if status.State != testtarget.StateFailed || status.Error == nil {
		t.Fatalf("expected failed with error, got %+v", status)
	}
	if status.Error.Code != testtarget.ErrorPrerequisiteMissing {
		t.Fatalf("expected prerequisite_missing code, got %s", status.Error.Code)
	}
}

func TestStatusUnknownJob(t *testing.T) {
	h := newHarness(t, passingPlugin())
	_, err := h.service.Status(context.Background(), "job-missing")
	if err == nil || codeOf(t, err) != testtarget.ErrorJobNotFound {
		t.Fatalf("expected job_not_found, got %v", err)
	}
}

func TestReportNotReady(t *testing.T) {
	block := make(chan struct{})
	plugin := scriptPlugin{id: "macos-electron", run: func(_ context.Context, _ testtarget.Request) (testtarget.Result, error) {
		<-block
		return testtarget.Result{Assertions: []testtarget.AssertionResult{{Name: "ok", Status: "passed"}}}, nil
	}}
	h := newHarness(t, plugin)
	started, err := h.service.Start(context.Background(), startRequest(h, ""))
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	job := started.Job
	_, _, err = h.service.Report(context.Background(), job.JobID)
	if err == nil || codeOf(t, err) != testtarget.ErrorReportNotReady {
		t.Fatalf("expected report_not_ready, got %v", err)
	}
	close(block)
	waitForService(t, h.service)
}

func TestReportUnknownJob(t *testing.T) {
	h := newHarness(t, passingPlugin())
	_, _, err := h.service.Report(context.Background(), "job-missing")
	if err == nil || codeOf(t, err) != testtarget.ErrorJobNotFound {
		t.Fatalf("expected job_not_found, got %v", err)
	}
}

func TestListFiltersSortsLimitsAndReportsHasMore(t *testing.T) {
	h := newHarness(t, passingPlugin())
	base := time.Date(2026, 11, 8, 8, 0, 0, 0, time.UTC)
	jobs := []testtarget.Job{
		listTestJob("job-a", "macos-electron", testtarget.StateFailed, base.Add(time.Minute), base.Add(30*time.Minute)),
		listTestJob("job-b", "macos-electron", testtarget.StateRunning, base.Add(20*time.Minute), base.Add(30*time.Minute)),
		listTestJob("job-z", "macos-electron", testtarget.StateFailed, base.Add(20*time.Minute), base.Add(30*time.Minute)),
		listTestJob("job-old-target", "retired-target", testtarget.StateFailed, base.Add(40*time.Minute), base.Add(40*time.Minute)),
	}
	for _, job := range jobs {
		writeJobRecord(t, h.jobs.Root(), job)
	}

	limit := 2
	result, err := h.service.List(context.Background(), testtarget.ListQuery{Limit: &limit})
	if err != nil {
		t.Fatalf("list recent: %v", err)
	}
	if !result.HasMore {
		t.Fatal("has_more = false, want true")
	}
	if len(result.Items) != 2 || result.Items[0].JobID != "job-old-target" || result.Items[1].JobID != "job-z" {
		t.Fatalf("recent order = %+v", result.Items)
	}

	states := []testtarget.State{testtarget.StateFailed}
	targetID := "macos-electron"
	filtered, err := h.service.List(context.Background(), testtarget.ListQuery{
		States:   &states,
		TargetID: &targetID,
	})
	if err != nil {
		t.Fatalf("list filtered: %v", err)
	}
	if filtered.HasMore || len(filtered.Items) != 2 {
		t.Fatalf("filtered result = %+v", filtered)
	}
	if filtered.Items[0].JobID != "job-z" || filtered.Items[1].JobID != "job-a" {
		t.Fatalf("filtered order = %+v", filtered.Items)
	}
	if !filtered.Items[0].UpdatedAt.Equal(base.Add(30 * time.Minute)) {
		t.Fatalf("updated_at = %s", filtered.Items[0].UpdatedAt)
	}
}

func TestListValidatesFiltersAndLimit(t *testing.T) {
	h := newHarness(t, passingPlugin())
	emptyStates := []testtarget.State{}
	badState := []testtarget.State{"unknown"}
	duplicateStates := []testtarget.State{testtarget.StateFailed, testtarget.StateFailed}
	emptyTarget := "  "
	zero := 0
	tooLarge := 101
	tests := []testtarget.ListQuery{
		{States: &emptyStates},
		{States: &badState},
		{States: &duplicateStates},
		{TargetID: &emptyTarget},
		{Limit: &zero},
		{Limit: &tooLarge},
	}
	for i, query := range tests {
		if _, err := h.service.List(context.Background(), query); err == nil || codeOf(t, err) != testtarget.ErrorInvalidArgument {
			t.Fatalf("case %d: expected invalid_argument, got %v", i, err)
		}
	}
}

func TestListDefaultLimitAndEmptyArrays(t *testing.T) {
	h := newHarness(t, passingPlugin())
	empty, err := h.service.List(context.Background(), testtarget.ListQuery{})
	if err != nil {
		t.Fatalf("list empty: %v", err)
	}
	if empty.Items == nil || empty.Issues == nil || len(empty.Items) != 0 || len(empty.Issues) != 0 || empty.HasMore {
		t.Fatalf("empty result = %#v", empty)
	}

	base := time.Date(2026, 11, 8, 8, 0, 0, 0, time.UTC)
	for i := 0; i < 21; i++ {
		id := fmt.Sprintf("job-default-%02d", i)
		writeJobRecord(t, h.jobs.Root(), listTestJob(id, "macos-electron", testtarget.StateRunning, base, base.Add(time.Duration(i)*time.Minute)))
	}
	result, err := h.service.List(context.Background(), testtarget.ListQuery{})
	if err != nil {
		t.Fatalf("list default limit: %v", err)
	}
	if len(result.Items) != 20 || !result.HasMore {
		t.Fatalf("default limit result: items=%d has_more=%t", len(result.Items), result.HasMore)
	}
}

func TestListUsesLegacyUpdatedFallbackAndStructuredEvidence(t *testing.T) {
	h := newHarness(t, passingPlugin())
	created := time.Date(2026, 11, 8, 8, 0, 0, 0, time.UTC)
	finished := created.Add(5 * time.Minute)
	valid := listTestJob("job-valid", "macos-electron", testtarget.StateSucceeded, created, time.Time{})
	valid.FinishedAt = &finished
	writeJobRecord(t, h.jobs.Root(), valid)
	if err := h.reports.Save(testtarget.Report{
		Version:        1,
		JobID:          valid.JobID,
		TargetID:       valid.TargetID,
		State:          valid.State,
		Summary:        testtarget.ReportSummary{Passed: 3},
		ScreenshotPath: filepath.Join(h.jobs.Root(), valid.JobID, "screenshot.png"),
	}); err != nil {
		t.Fatalf("save report: %v", err)
	}
	logPath, err := h.jobs.LogPath(valid.JobID)
	if err != nil {
		t.Fatalf("log path: %v", err)
	}
	if err := os.WriteFile(logPath, []byte("structured test log\n"), 0o600); err != nil {
		t.Fatalf("write log: %v", err)
	}

	corruptReport := listTestJob("job-corrupt-report", "macos-electron", testtarget.StateFailed, created.Add(-time.Minute), created)
	writeJobRecord(t, h.jobs.Root(), corruptReport)
	corruptReportPath, err := h.reports.ReportPath(corruptReport.JobID)
	if err != nil {
		t.Fatalf("corrupt report path: %v", err)
	}
	if err := os.WriteFile(corruptReportPath, []byte("{bad report"), 0o600); err != nil {
		t.Fatalf("write corrupt report: %v", err)
	}
	corruptJobDir := filepath.Join(h.jobs.Root(), "job-corrupt-job")
	if err := os.MkdirAll(corruptJobDir, 0o700); err != nil {
		t.Fatalf("mkdir corrupt job: %v", err)
	}
	if err := os.WriteFile(filepath.Join(corruptJobDir, "job.json"), []byte("{bad job"), 0o600); err != nil {
		t.Fatalf("write corrupt job: %v", err)
	}

	result, err := h.service.List(context.Background(), testtarget.ListQuery{})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(result.Items) != 2 || len(result.Issues) != 2 {
		t.Fatalf("list result = %+v", result)
	}
	var validItem testtarget.ListItem
	for _, item := range result.Items {
		if item.JobID == valid.JobID {
			validItem = item
		}
	}
	if validItem.JobID == "" || !validItem.UpdatedAt.Equal(finished) {
		t.Fatalf("legacy updated_at fallback item = %+v", validItem)
	}
	if !validItem.CreatedAt.Equal(created) || validItem.StartedAt == nil || !validItem.StartedAt.Equal(created) || validItem.FinishedAt == nil || !validItem.FinishedAt.Equal(finished) {
		t.Fatalf("lifecycle timestamps = %+v", validItem)
	}
	if validItem.ArtifactSHA256 != valid.JobID+"-sha" {
		t.Fatalf("artifact_sha256 = %q", validItem.ArtifactSHA256)
	}
	if validItem.ReportSummary == nil || validItem.ReportSummary.Passed != 3 {
		t.Fatalf("report summary = %+v", validItem.ReportSummary)
	}
	wantKinds := []string{"job_record", "report", "test_log"}
	if len(validItem.EvidenceRefs) != len(wantKinds) {
		t.Fatalf("evidence refs = %+v", validItem.EvidenceRefs)
	}
	for i, ref := range validItem.EvidenceRefs {
		if ref.Kind != wantKinds[i] {
			t.Fatalf("evidence[%d] = %+v", i, ref)
		}
		if _, err := os.Stat(ref.Path); err != nil {
			t.Fatalf("evidence[%d] does not exist: %v", i, err)
		}
	}
	if result.Issues[0].JobID != "job-corrupt-job" || result.Issues[0].Code != testtarget.IssueCorruptJobRecord {
		t.Fatalf("issues[0] = %+v", result.Issues[0])
	}
	if result.Issues[1].JobID != "job-corrupt-report" || result.Issues[1].Code != testtarget.IssueCorruptReportRecord {
		t.Fatalf("issues[1] = %+v", result.Issues[1])
	}
}

func TestListRootScanFailureIsInternal(t *testing.T) {
	h := newHarness(t, passingPlugin())
	if err := os.Rename(h.jobs.Root(), h.jobs.Root()+"-moved"); err != nil {
		t.Fatalf("move jobs root: %v", err)
	}
	if _, err := h.service.List(context.Background(), testtarget.ListQuery{}); err == nil || codeOf(t, err) != testtarget.ErrorInternal {
		t.Fatalf("expected internal scan error, got %v", err)
	}
}

func listTestJob(id, targetID string, state testtarget.State, created, updated time.Time) testtarget.Job {
	started := created
	stage := testtarget.StageFinished
	if state == testtarget.StateRunning {
		stage = testtarget.StageRunningTest
	}
	return testtarget.Job{
		Version:   1,
		JobID:     id,
		TargetID:  targetID,
		PluginID:  "macos-electron",
		Artifact:  testtarget.JobArtifact{SHA256: id + "-sha"},
		State:     state,
		Stage:     stage,
		CreatedAt: created,
		StartedAt: &started,
		UpdatedAt: updated,
	}
}

func writeJobRecord(t *testing.T, root string, job testtarget.Job) {
	t.Helper()
	dir := filepath.Join(root, job.JobID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("mkdir job %s: %v", job.JobID, err)
	}
	data, err := json.MarshalIndent(job, "", "  ")
	if err != nil {
		t.Fatalf("marshal job %s: %v", job.JobID, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "job.json"), append(data, '\n'), 0o600); err != nil {
		t.Fatalf("write job %s: %v", job.JobID, err)
	}
}
