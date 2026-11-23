package platform

import (
	"context"
	"os"
	"strings"
	"testing"
)

func TestLogReadsByByteOffsetAndRedactsCredentials(t *testing.T) {
	h := newHarness(t, passingPlugin())
	job := listTestJob("job-log01", "macos-electron", "running", h.service.now(), h.service.now())
	writeJobRecord(t, h.jobs.Root(), job)
	path, err := h.jobs.LogPath(job.JobID)
	if err != nil {
		t.Fatalf("log path: %v", err)
	}
	raw := []byte("token=topsecret\npassword: \"hunter2\"\nAuthorization: Bearer abc123\ninvalid=\xff\n")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatalf("write log: %v", err)
	}

	first, err := h.service.Log(context.Background(), job.JobID, 0, 12)
	if err != nil {
		t.Fatalf("first log read: %v", err)
	}
	if first.NextAfter != 12 || first.EOF || !first.Truncated {
		t.Fatalf("first cursor result = %+v", first)
	}
	second, err := h.service.Log(context.Background(), job.JobID, first.NextAfter, MaxLogLimitBytes)
	if err != nil {
		t.Fatalf("second log read: %v", err)
	}
	combined := first.Text + second.Text
	for _, secret := range []string{"topsecret", "topsec", "ret\n", "hunter2", "abc123"} {
		if strings.Contains(combined, secret) {
			t.Fatalf("log leaked %q: %q", secret, combined)
		}
	}
	if !strings.Contains(combined, "[REDACTED]") || !strings.Contains(combined, "�") {
		t.Fatalf("redacted/normalized log = %q", combined)
	}
	if !second.EOF || second.Truncated || second.NextAfter != int64(len(raw)) {
		t.Fatalf("second cursor result = %+v", second)
	}
}

func TestLogChunkEndingAtNewlineDoesNotInventPartialLine(t *testing.T) {
	h := newHarness(t, passingPlugin())
	job := listTestJob("job-log-boundary", "macos-electron", "running", h.service.now(), h.service.now())
	writeJobRecord(t, h.jobs.Root(), job)
	path, err := h.jobs.LogPath(job.JobID)
	if err != nil {
		t.Fatalf("log path: %v", err)
	}
	if err := os.WriteFile(path, []byte("abc\nxyz\n"), 0o600); err != nil {
		t.Fatalf("write log: %v", err)
	}
	first, err := h.service.Log(context.Background(), job.JobID, 0, 4)
	if err != nil {
		t.Fatalf("first log read: %v", err)
	}
	if first.Text != "abc\n" || first.NextAfter != 4 || !first.Truncated {
		t.Fatalf("newline boundary result = %+v", first)
	}
}

func TestLogStableErrors(t *testing.T) {
	h := newHarness(t, passingPlugin())
	if _, err := h.service.Log(context.Background(), "job-missing", 0, DefaultLogLimitBytes); err == nil || codeOf(t, err) != "job_not_found" {
		t.Fatalf("unknown job error = %v", err)
	}
	job := listTestJob("job-log02", "macos-electron", "running", h.service.now(), h.service.now())
	writeJobRecord(t, h.jobs.Root(), job)
	if _, err := h.service.Log(context.Background(), job.JobID, 0, DefaultLogLimitBytes); err == nil || codeOf(t, err) != "log_not_ready" {
		t.Fatalf("not ready error = %v", err)
	}
	path, err := h.jobs.LogPath(job.JobID)
	if err != nil {
		t.Fatalf("log path: %v", err)
	}
	if err := os.WriteFile(path, []byte("abc"), 0o600); err != nil {
		t.Fatalf("write log: %v", err)
	}
	for _, after := range []int64{-1, 4} {
		if _, err := h.service.Log(context.Background(), job.JobID, after, DefaultLogLimitBytes); err == nil || codeOf(t, err) != "invalid_log_offset" {
			t.Fatalf("after %d error = %v", after, err)
		}
	}
	for _, limit := range []int{0, MaxLogLimitBytes + 1} {
		if _, err := h.service.Log(context.Background(), job.JobID, 0, limit); err == nil || codeOf(t, err) != "invalid_argument" {
			t.Fatalf("limit %d error = %v", limit, err)
		}
	}
}
