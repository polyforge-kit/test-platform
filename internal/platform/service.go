package platform

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/xt-line/polyforge-kit/test-platform/e2e-platform/internal/testtarget"
)

type JobRepository interface {
	Create(job testtarget.Job) error
	Save(job testtarget.Job) error
	Get(jobID string) (testtarget.Job, error)
	List() (testtarget.JobScan, error)
	JobDir(jobID string) (string, error)
	LogPath(jobID string) (string, error)
}

type ReportRepository interface {
	Save(report testtarget.Report) error
	Get(jobID string) (testtarget.Report, error)
	ReportPath(jobID string) (string, error)
}

type ArtifactStager interface {
	Inspect(path, expectedSHA256 string) (testtarget.ArtifactInput, error)
	Stage(ctx context.Context, input testtarget.ArtifactInput, destination string) (testtarget.Artifact, error)
}

type Options struct {
	RunTimeout time.Duration
	Now        func() time.Time
	NewJobID   func() (string, error)
}

type Service struct {
	targets   map[string]testtarget.Target
	jobs      JobRepository
	reports   ReportRepository
	artifacts ArtifactStager
	plugins   testtarget.PluginResolver
	timeout   time.Duration
	now       func() time.Time
	newJobID  func() (string, error)

	activeMu    sync.Mutex
	active      bool
	activeJobID string
	wg          sync.WaitGroup
}

func NewService(
	targets []testtarget.Target,
	jobs JobRepository,
	reports ReportRepository,
	artifacts ArtifactStager,
	plugins testtarget.PluginResolver,
	options Options,
) (*Service, error) {
	if len(targets) == 0 {
		return nil, fmt.Errorf("at least one target is required")
	}
	if jobs == nil || reports == nil || artifacts == nil || plugins == nil {
		return nil, fmt.Errorf("service dependencies are required")
	}
	if options.RunTimeout <= 0 {
		options.RunTimeout = 10 * time.Minute
	}
	if options.Now == nil {
		options.Now = time.Now
	}
	if options.NewJobID == nil {
		options.NewJobID = newJobID
	}

	catalog := make(map[string]testtarget.Target, len(targets))
	for _, target := range targets {
		if _, exists := catalog[target.ID]; exists {
			return nil, fmt.Errorf("duplicate target %q", target.ID)
		}
		catalog[target.ID] = target
	}
	return &Service{
		targets:   catalog,
		jobs:      jobs,
		reports:   reports,
		artifacts: artifacts,
		plugins:   plugins,
		timeout:   options.RunTimeout,
		now:       options.Now,
		newJobID:  options.NewJobID,
	}, nil
}

func (s *Service) Start(ctx context.Context, targetID, artifactPath, artifactSHA256 string) (testtarget.Job, error) {
	targetID = strings.TrimSpace(targetID)
	if err := s.reserve(); err != nil {
		return testtarget.Job{}, err
	}
	reservedByJob := false
	defer func() {
		if !reservedByJob {
			s.release("")
		}
	}()

	target, ok := s.targets[targetID]
	if !ok {
		return testtarget.Job{}, &testtarget.TestError{
			Code:    testtarget.ErrorInvalidTarget,
			Message: fmt.Sprintf("target %q is not configured", targetID),
		}
	}
	plugin, err := s.plugins.Resolve(target.Plugin)
	if err != nil {
		return testtarget.Job{}, &testtarget.TestError{
			Code:    testtarget.ErrorInvalidTarget,
			Message: fmt.Sprintf("target %q has no available plugin", targetID),
			Cause:   err,
		}
	}
	input, err := s.artifacts.Inspect(artifactPath, artifactSHA256)
	if err != nil {
		return testtarget.Job{}, err
	}
	if err := ctx.Err(); err != nil {
		return testtarget.Job{}, &testtarget.TestError{
			Code:    testtarget.ErrorInternal,
			Message: "test start was canceled",
			Cause:   err,
		}
	}

	id, err := s.newJobID()
	if err != nil {
		return testtarget.Job{}, &testtarget.TestError{
			Code:    testtarget.ErrorInternal,
			Message: "could not create a job id",
			Cause:   err,
		}
	}
	now := s.now().UTC()
	job := testtarget.Job{
		Version:  1,
		JobID:    id,
		TargetID: target.ID,
		PluginID: target.Plugin,
		Artifact: testtarget.JobArtifact{
			SourcePath: input.SourcePath,
			SizeBytes:  input.SizeBytes,
			SHA256:     input.SHA256,
		},
		State:     testtarget.StateRunning,
		Stage:     testtarget.StagePreparing,
		CreatedAt: now,
		StartedAt: &now,
		UpdatedAt: now,
	}
	if err := s.jobs.Create(job); err != nil {
		return testtarget.Job{}, &testtarget.TestError{
			Code:    testtarget.ErrorInternal,
			Message: "could not persist the test job",
			Cause:   err,
		}
	}

	s.activeMu.Lock()
	s.activeJobID = job.JobID
	s.activeMu.Unlock()
	reservedByJob = true
	s.wg.Add(1)
	go s.run(job, target, plugin, input)
	return job, nil
}

func (s *Service) Status(_ context.Context, jobID string) (testtarget.StatusResult, error) {
	jobID = strings.TrimSpace(jobID)
	if jobID == "" {
		return testtarget.StatusResult{}, invalidArgument("job_id is required")
	}
	job, err := s.jobs.Get(jobID)
	if errors.Is(err, os.ErrNotExist) {
		return testtarget.StatusResult{}, &testtarget.TestError{
			Code:    testtarget.ErrorJobNotFound,
			Message: fmt.Sprintf("job %q was not found", jobID),
		}
	}
	if err != nil {
		return testtarget.StatusResult{}, &testtarget.TestError{
			Code:    testtarget.ErrorInternal,
			Message: "could not read the test job",
			Cause:   err,
		}
	}
	var summary *testtarget.ReportSummary
	report, reportErr := s.reports.Get(jobID)
	if reportErr == nil {
		copied := report.Summary
		summary = &copied
	} else if !errors.Is(reportErr, os.ErrNotExist) {
		return testtarget.StatusResult{}, &testtarget.TestError{
			Code:    testtarget.ErrorInternal,
			Message: "could not read the test report summary",
			Cause:   reportErr,
		}
	}
	return testtarget.StatusResult{
		JobID:         job.JobID,
		TargetID:      job.TargetID,
		State:         job.State,
		Stage:         job.Stage,
		CreatedAt:     job.CreatedAt,
		StartedAt:     job.StartedAt,
		FinishedAt:    job.FinishedAt,
		Error:         job.Error,
		ReportSummary: summary,
	}, nil
}

func (s *Service) Report(_ context.Context, jobID string) (testtarget.Report, string, error) {
	jobID = strings.TrimSpace(jobID)
	if jobID == "" {
		return testtarget.Report{}, "", invalidArgument("job_id is required")
	}
	if _, err := s.jobs.Get(jobID); errors.Is(err, os.ErrNotExist) {
		return testtarget.Report{}, "", &testtarget.TestError{
			Code:    testtarget.ErrorJobNotFound,
			Message: fmt.Sprintf("job %q was not found", jobID),
		}
	} else if err != nil {
		return testtarget.Report{}, "", &testtarget.TestError{
			Code:    testtarget.ErrorInternal,
			Message: "could not read the test job",
			Cause:   err,
		}
	}
	report, err := s.reports.Get(jobID)
	if errors.Is(err, os.ErrNotExist) {
		return testtarget.Report{}, "", &testtarget.TestError{
			Code:    testtarget.ErrorReportNotReady,
			Message: fmt.Sprintf("report for job %q is not ready", jobID),
		}
	}
	if err != nil {
		return testtarget.Report{}, "", &testtarget.TestError{
			Code:    testtarget.ErrorInternal,
			Message: "could not read the test report",
			Cause:   err,
		}
	}
	path, err := s.reports.ReportPath(jobID)
	if err != nil {
		return testtarget.Report{}, "", &testtarget.TestError{
			Code:    testtarget.ErrorInternal,
			Message: "could not resolve the test report path",
			Cause:   err,
		}
	}
	return report, path, nil
}

func (s *Service) Wait(ctx context.Context) error {
	done := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Service) run(job testtarget.Job, target testtarget.Target, plugin testtarget.Plugin, input testtarget.ArtifactInput) {
	defer s.wg.Done()
	defer s.release(job.JobID)

	started := s.now().UTC()
	if job.StartedAt != nil {
		started = *job.StartedAt
	}
	var result testtarget.Result
	var runErr error
	runStage := testtarget.StagePreparing

	dir, err := s.jobs.JobDir(job.JobID)
	if err != nil {
		s.finishFailure(&job, started, result, testtarget.StagePreparing, internalError("could not resolve the job workspace", err))
		return
	}
	logPath, err := s.jobs.LogPath(job.JobID)
	if err != nil {
		s.finishFailure(&job, started, result, testtarget.StagePreparing, internalError("could not resolve the test log", err))
		return
	}
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		s.finishFailure(&job, started, result, testtarget.StagePreparing, internalError("could not open the test log", err))
		return
	}
	defer logFile.Close()
	fmt.Fprintf(logFile, "test %s target=%s plugin=%s\n", job.JobID, job.TargetID, job.PluginID)

	ctx, cancel := context.WithTimeout(context.Background(), s.timeout)
	defer cancel()

	staged, err := s.artifacts.Stage(ctx, input, filepath.Join(dir, "input", "artifact.bin"))
	if err != nil {
		runErr = err
	} else {
		job.Artifact.StagedPath = staged.Path
		job.Artifact.SizeBytes = staged.SizeBytes
		job.Artifact.SHA256 = staged.SHA256
		runStage = testtarget.StageRunningTest
		job.Stage = runStage
		if err := s.jobs.Save(job); err != nil {
			runErr = internalError("could not persist test progress", err)
		} else {
			fmt.Fprintf(logFile, "artifact staged path=%s size=%d sha256=%s\n", staged.Path, staged.SizeBytes, staged.SHA256)
			result, runErr = plugin.Run(ctx, testtarget.Request{
				JobID:     job.JobID,
				TargetID:  job.TargetID,
				Workspace: dir,
				Artifact:  staged,
				Settings:  target.Settings,
				Log:       logFile,
				Env:       os.Environ(),
			})
		}
	}

	if runErr == nil {
		runStage = testtarget.StageRecordingReport
		job.Stage = runStage
		if err := s.jobs.Save(job); err != nil {
			job.Stage = testtarget.StageRunningTest
			s.finishFailure(&job, started, result, job.Stage, internalError("could not persist report progress", err))
			return
		}
	}
	s.finish(&job, started, result, runStage, runErr)
}

func (s *Service) finishFailure(job *testtarget.Job, started time.Time, result testtarget.Result, stage testtarget.Stage, err error) {
	s.finish(job, started, result, stage, err)
}

func (s *Service) finish(job *testtarget.Job, started time.Time, result testtarget.Result, failureStage testtarget.Stage, runErr error) {
	finished := s.now().UTC()
	state := testtarget.StateSucceeded
	jobErr := errorFrom(runErr)
	if jobErr == nil {
		jobErr = assertionFailure(result.Assertions)
	}
	if jobErr != nil {
		state = testtarget.StateFailed
	}
	if state == testtarget.StateFailed {
		job.Stage = failureStage
	}
	report := buildReport(*job, result, state, started, finished, jobErr)
	if err := s.reports.Save(report); err != nil {
		job.State = testtarget.StateFailed
		job.Stage = failureStage
		job.FinishedAt = &finished
		job.Error = &testtarget.JobError{
			Code:    testtarget.ErrorInternal,
			Message: "could not save the test report",
		}
		fmt.Fprintf(os.Stderr, "persist failed test report for %s: %v\n", job.JobID, err)
		_ = s.jobs.Save(*job)
		return
	}

	job.State = state
	job.Stage = testtarget.StageFinished
	job.FinishedAt = &finished
	job.Error = jobErr
	if err := s.jobs.Save(*job); err != nil {
		fmt.Fprintf(os.Stderr, "persist final job state for %s: %v\n", job.JobID, err)
	}
}

func buildReport(job testtarget.Job, result testtarget.Result, state testtarget.State, started, finished time.Time, jobErr *testtarget.JobError) testtarget.Report {
	assertions := append([]testtarget.AssertionResult(nil), result.Assertions...)
	summary := summarize(assertions, jobErr)
	return testtarget.Report{
		Version:        1,
		JobID:          job.JobID,
		TargetID:       job.TargetID,
		PluginID:       job.PluginID,
		State:          state,
		Artifact:       testtarget.ReportArtifact{SHA256: job.Artifact.SHA256, SizeBytes: job.Artifact.SizeBytes},
		StartedAt:      started,
		FinishedAt:     &finished,
		DurationMS:     finished.Sub(started).Milliseconds(),
		Summary:        summary,
		Assertions:     assertions,
		ScreenshotPath: result.ScreenshotPath,
		Error:          jobErr,
	}
}

func summarize(assertions []testtarget.AssertionResult, jobErr *testtarget.JobError) testtarget.ReportSummary {
	var summary testtarget.ReportSummary
	for _, assertion := range assertions {
		if assertion.Status == "passed" {
			summary.Passed++
		} else {
			summary.Failed++
		}
	}
	if jobErr != nil {
		summary.Errors = 1
	}
	return summary
}

func assertionFailure(assertions []testtarget.AssertionResult) *testtarget.JobError {
	if len(assertions) == 0 {
		return &testtarget.JobError{Code: testtarget.ErrorTestFailed, Message: "test produced no assertion results"}
	}
	for _, assertion := range assertions {
		if assertion.Status != "passed" {
			return &testtarget.JobError{Code: testtarget.ErrorTestFailed, Message: "one or more e2e assertions failed"}
		}
	}
	return nil
}

func errorFrom(err error) *testtarget.JobError {
	if err == nil {
		return nil
	}
	code := testtarget.ErrorTestFailed
	var coded testtarget.CodedError
	if errors.As(err, &coded) && coded.ErrorCode() != "" {
		code = coded.ErrorCode()
	}
	message := err.Error()
	if errors.Is(err, context.DeadlineExceeded) {
		message = "test timed out"
	} else if errors.Is(err, context.Canceled) {
		message = "test was canceled"
	}
	if strings.TrimSpace(message) == "" {
		message = "test failed"
	}
	return &testtarget.JobError{Code: code, Message: message}
}

func internalError(message string, cause error) error {
	return &testtarget.TestError{Code: testtarget.ErrorInternal, Message: message, Cause: cause}
}

func invalidArgument(message string) error {
	return &testtarget.TestError{Code: testtarget.ErrorInvalidArgument, Message: message}
}

func (s *Service) reserve() error {
	s.activeMu.Lock()
	defer s.activeMu.Unlock()
	if s.active {
		message := "another test start is being prepared"
		if s.activeJobID != "" {
			message = fmt.Sprintf("test %s is already running", s.activeJobID)
		}
		return &testtarget.TestError{Code: testtarget.ErrorTestBusy, Message: message}
	}
	s.active = true
	s.activeJobID = ""
	return nil
}

func (s *Service) release(jobID string) {
	s.activeMu.Lock()
	defer s.activeMu.Unlock()
	if jobID == "" || s.activeJobID == jobID {
		s.active = false
		s.activeJobID = ""
	}
}

func newJobID() (string, error) {
	var random [12]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", err
	}
	return "job-" + hex.EncodeToString(random[:]), nil
}
