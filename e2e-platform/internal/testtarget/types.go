package testtarget

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"time"
)

type State string

const (
	StateRunning     State = "running"
	StateSucceeded   State = "succeeded"
	StateFailed      State = "failed"
	StateInterrupted State = "interrupted"
)

func (s State) Terminal() bool {
	return s == StateSucceeded || s == StateFailed || s == StateInterrupted
}

type Stage string

const (
	StagePreparing       Stage = "preparing"
	StageRunningTest     Stage = "running_test"
	StageRecordingReport Stage = "recording_report"
	StageFinished        Stage = "finished"
)

const (
	ErrorInvalidArgument          = "invalid_argument"
	ErrorInvalidTarget            = "invalid_target"
	ErrorIdempotencyConflict      = "idempotency_conflict"
	ErrorTestBusy                 = "test_busy"
	ErrorJobNotFound              = "job_not_found"
	ErrorArtifactUnavailable      = "artifact_unavailable"
	ErrorArtifactChecksumMismatch = "artifact_checksum_mismatch"
	ErrorTestFailed               = "test_failed"
	ErrorPrerequisiteMissing      = "prerequisite_missing"
	ErrorReportNotReady           = "report_not_ready"
	ErrorLogNotReady              = "log_not_ready"
	ErrorInvalidLogOffset         = "invalid_log_offset"
	ErrorInternal                 = "internal"
	ErrorInterrupted              = "interrupted"
)

type JobError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type ArtifactInput struct {
	SourcePath     string
	SizeBytes      int64
	SHA256         string
	ExpectedSHA256 string
}

type Artifact struct {
	Path      string
	SizeBytes int64
	SHA256    string
}

type JobArtifact struct {
	SourcePath string `json:"source_path"`
	StagedPath string `json:"staged_path,omitempty"`
	SizeBytes  int64  `json:"size_bytes"`
	SHA256     string `json:"sha256"`
}

type Job struct {
	Version     int         `json:"version"`
	JobID       string      `json:"job_id"`
	RequestID   string      `json:"request_id,omitempty"`
	InputDigest string      `json:"input_digest,omitempty"`
	TargetID    string      `json:"target_id"`
	PluginID    string      `json:"plugin_id"`
	Artifact    JobArtifact `json:"artifact"`
	State       State       `json:"state"`
	Stage       Stage       `json:"stage"`
	CreatedAt   time.Time   `json:"created_at"`
	StartedAt   *time.Time  `json:"started_at,omitempty"`
	FinishedAt  *time.Time  `json:"finished_at,omitempty"`
	UpdatedAt   time.Time   `json:"updated_at,omitempty"`
	Error       *JobError   `json:"error,omitempty"`
}

type StartRequest struct {
	RequestID      string
	TargetID       string
	ArtifactPath   string
	ArtifactSHA256 string
}

type StartResult struct {
	Job    Job
	Reused bool
}

const (
	IssueCorruptJobRecord    = "corrupt_job_record"
	IssueCorruptReportRecord = "corrupt_report_record"
)

type ListIssue struct {
	JobID   string `json:"job_id"`
	Code    string `json:"code"`
	Message string `json:"message"`
	Path    string `json:"path"`
}

type JobScan struct {
	Jobs   []Job
	Issues []ListIssue
}

type AssertionResult struct {
	Name       string `json:"name"`
	Status     string `json:"status"`
	DurationMS int64  `json:"duration_ms"`
	Message    string `json:"message,omitempty"`
}

type ReportArtifact struct {
	SHA256    string `json:"sha256"`
	SizeBytes int64  `json:"size_bytes"`
}

type ReportSummary struct {
	Passed int `json:"passed"`
	Failed int `json:"failed"`
	Errors int `json:"errors"`
}

type Report struct {
	Version        int               `json:"version"`
	JobID          string            `json:"job_id"`
	TargetID       string            `json:"target_id"`
	PluginID       string            `json:"plugin_id"`
	State          State             `json:"state"`
	Artifact       ReportArtifact    `json:"artifact"`
	StartedAt      time.Time         `json:"started_at"`
	FinishedAt     *time.Time        `json:"finished_at"`
	DurationMS     int64             `json:"duration_ms"`
	Summary        ReportSummary     `json:"summary"`
	Assertions     []AssertionResult `json:"assertions"`
	ScreenshotPath string            `json:"screenshot_path,omitempty"`
	Error          *JobError         `json:"error"`
}

type StatusResult struct {
	JobID         string         `json:"job_id"`
	TargetID      string         `json:"target_id"`
	State         State          `json:"state"`
	Stage         Stage          `json:"stage"`
	CreatedAt     time.Time      `json:"created_at"`
	StartedAt     *time.Time     `json:"started_at"`
	FinishedAt    *time.Time     `json:"finished_at"`
	Error         *JobError      `json:"error"`
	ReportSummary *ReportSummary `json:"report_summary"`
}

type ListQuery struct {
	States   *[]State
	TargetID *string
	Limit    *int
}

type EvidenceRef struct {
	Kind string `json:"kind"`
	Path string `json:"path"`
}

type ListItem struct {
	JobID          string         `json:"job_id"`
	TargetID       string         `json:"target_id"`
	ArtifactSHA256 string         `json:"artifact_sha256"`
	State          State          `json:"state"`
	Stage          Stage          `json:"stage"`
	Error          *JobError      `json:"error"`
	ReportSummary  *ReportSummary `json:"report_summary"`
	CreatedAt      time.Time      `json:"created_at"`
	StartedAt      *time.Time     `json:"started_at"`
	FinishedAt     *time.Time     `json:"finished_at"`
	UpdatedAt      time.Time      `json:"updated_at"`
	EvidenceRefs   []EvidenceRef  `json:"evidence_refs"`
}

type ListResult struct {
	Items   []ListItem  `json:"items"`
	HasMore bool        `json:"has_more"`
	Issues  []ListIssue `json:"issues"`
}

type LogResult struct {
	Text      string `json:"text"`
	NextAfter int64  `json:"next_after"`
	EOF       bool   `json:"eof"`
	Truncated bool   `json:"truncated"`
}

type Target struct {
	ID       string          `json:"id"`
	Plugin   string          `json:"plugin"`
	Settings json.RawMessage `json:"settings"`
}

type Request struct {
	JobID     string
	TargetID  string
	Workspace string
	Artifact  Artifact
	Settings  json.RawMessage
	Log       io.Writer
	Env       []string
}

type Result struct {
	Assertions     []AssertionResult
	ScreenshotPath string
}

type Plugin interface {
	ID() string
	Validate(settings json.RawMessage) error
	Run(ctx context.Context, req Request) (Result, error)
}

type PluginResolver interface {
	Resolve(id string) (Plugin, error)
}

type PrerequisiteChecker interface {
	CheckPrerequisites(ctx context.Context) error
}

type CodedError interface {
	error
	ErrorCode() string
}

type TestError struct {
	Code    string
	Message string
	Cause   error
}

func (e *TestError) Error() string {
	return e.Message
}

func (e *TestError) Unwrap() error {
	return e.Cause
}

func (e *TestError) ErrorCode() string {
	return e.Code
}

var (
	ErrPluginNotFound  = errors.New("plugin not registered")
	ErrRequestIDExists = errors.New("request id already exists")
)
