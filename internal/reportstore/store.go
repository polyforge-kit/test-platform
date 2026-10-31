package reportstore

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sync"

	"github.com/xt-line/polyforge-kit/test-platform/e2e-platform/internal/testtarget"
)

var jobIDPattern = regexp.MustCompile(`^job-[A-Za-z0-9-]+$`)

type Store struct {
	root string
	mu   sync.RWMutex
}

func New(root string) (*Store, error) {
	absolute, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("resolve report store root: %w", err)
	}
	if err := os.MkdirAll(absolute, 0o700); err != nil {
		return nil, fmt.Errorf("create report store root: %w", err)
	}
	return &Store{root: absolute}, nil
}

func (s *Store) Save(report testtarget.Report) error {
	if !jobIDPattern.MatchString(report.JobID) {
		return fmt.Errorf("invalid job id")
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	path := s.reportPath(report.JobID)
	if _, err := os.Stat(path); err == nil {
		return fmt.Errorf("report for job %q already exists", report.JobID)
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("inspect report path: %w", err)
	}
	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal report: %w", err)
	}
	data = append(data, '\n')

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create report directory: %w", err)
	}
	temp, err := os.CreateTemp(dir, ".report-*.tmp")
	if err != nil {
		return fmt.Errorf("create temporary report: %w", err)
	}
	tempPath := temp.Name()
	defer os.Remove(tempPath)
	if err := temp.Chmod(0o600); err != nil {
		temp.Close()
		return fmt.Errorf("set report permissions: %w", err)
	}
	if _, err := temp.Write(data); err != nil {
		temp.Close()
		return fmt.Errorf("write report: %w", err)
	}
	if err := temp.Sync(); err != nil {
		temp.Close()
		return fmt.Errorf("sync report: %w", err)
	}
	if err := temp.Close(); err != nil {
		return fmt.Errorf("close report: %w", err)
	}
	if err := os.Rename(tempPath, path); err != nil {
		return fmt.Errorf("publish report: %w", err)
	}
	return nil
}

func (s *Store) Get(jobID string) (testtarget.Report, error) {
	path, err := s.ReportPath(jobID)
	if err != nil {
		return testtarget.Report{}, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return testtarget.Report{}, os.ErrNotExist
	}
	if err != nil {
		return testtarget.Report{}, fmt.Errorf("read report: %w", err)
	}
	var report testtarget.Report
	if err := json.Unmarshal(data, &report); err != nil {
		return testtarget.Report{}, fmt.Errorf("decode report: %w", err)
	}
	if report.JobID != jobID {
		return testtarget.Report{}, fmt.Errorf("report job id mismatch")
	}
	return report, nil
}

func (s *Store) ReportPath(jobID string) (string, error) {
	if !jobIDPattern.MatchString(jobID) {
		return "", fmt.Errorf("invalid job id")
	}
	return s.reportPath(jobID), nil
}

func (s *Store) reportPath(jobID string) string {
	return filepath.Join(s.root, jobID, "report.json")
}
