package platform

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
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
	return &harness{service: service, source: source, sha: sha256Hex(payload)}
}

func waitForService(t *testing.T, s *Service) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.Wait(ctx); err != nil {
		t.Fatalf("service did not settle: %v", err)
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
	job, err := h.service.Start(context.Background(), "macos-electron", h.source, h.sha)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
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
	first, err := h.service.Start(context.Background(), "macos-electron", h.source, h.sha)
	if err != nil {
		t.Fatalf("first start: %v", err)
	}
	_, err = h.service.Start(context.Background(), "macos-electron", h.source, h.sha)
	if err == nil || codeOf(t, err) != testtarget.ErrorTestBusy {
		t.Fatalf("expected test_busy, got %v", err)
	}
	close(block)
	waitForService(t, h.service)
	// 释放后应能再次启动。
	if _, err := h.service.Start(context.Background(), "macos-electron", h.source, h.sha); err != nil {
		t.Fatalf("restart after release: %v", err)
	}
	waitForService(t, h.service)
	_ = first
}

func TestStartUnknownTarget(t *testing.T) {
	h := newHarness(t, passingPlugin())
	_, err := h.service.Start(context.Background(), "ios", h.source, h.sha)
	if err == nil || codeOf(t, err) != testtarget.ErrorInvalidTarget {
		t.Fatalf("expected invalid_target, got %v", err)
	}
}

func TestStartChecksumMismatchDoesNotCreateJob(t *testing.T) {
	h := newHarness(t, passingPlugin())
	_, err := h.service.Start(context.Background(), "macos-electron", h.source, sha256Hex([]byte("other")))
	if err == nil || codeOf(t, err) != testtarget.ErrorArtifactChecksumMismatch {
		t.Fatalf("expected artifact_checksum_mismatch, got %v", err)
	}
	// 没有 job 被创建，仍能再次 Start。
	if _, err := h.service.Start(context.Background(), "macos-electron", h.source, h.sha); err != nil {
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
	job, err := h.service.Start(context.Background(), "macos-electron", h.source, h.sha)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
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
	job, err := h.service.Start(context.Background(), "macos-electron", h.source, h.sha)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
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
	job, err := h.service.Start(context.Background(), "macos-electron", h.source, h.sha)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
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
