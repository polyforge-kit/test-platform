package jobstore

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/xt-line/polyforge-kit/test-platform/e2e-platform/internal/testtarget"
)

var jobIDPattern = regexp.MustCompile(`^job-[A-Za-z0-9-]+$`)
var requestIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)
var digestPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)

type Store struct {
	root string
	mu   sync.RWMutex
	now  func() time.Time
}

func New(root string) (*Store, error) {
	absolute, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("resolve job store root: %w", err)
	}
	if err := os.MkdirAll(absolute, 0o700); err != nil {
		return nil, fmt.Errorf("create job store root: %w", err)
	}
	return &Store{root: absolute, now: time.Now}, nil
}

func (s *Store) Root() string {
	return s.root
}

func (s *Store) Create(job testtarget.Job) error {
	if err := validateJobID(job.JobID); err != nil {
		return err
	}
	if err := validateIdempotency(job.RequestID, job.InputDigest); err != nil {
		return err
	}
	if job.State != testtarget.StateRunning {
		return fmt.Errorf("new job must be running")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if job.RequestID != "" {
		if _, err := s.findByRequestIDLocked(job.RequestID); err == nil {
			return testtarget.ErrRequestIDExists
		} else if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("check request id uniqueness: %w", err)
		}
	}

	dir := s.jobDir(job.JobID)
	if _, err := os.Stat(filepath.Join(dir, "job.json")); err == nil {
		return fmt.Errorf("job %q already exists", job.JobID)
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("inspect job path: %w", err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create job directory: %w", err)
	}
	job.UpdatedAt = job.CreatedAt
	return s.writeLocked(job)
}

func (s *Store) FindByRequestID(requestID string) (testtarget.Job, error) {
	if !requestIDPattern.MatchString(requestID) {
		return testtarget.Job{}, fmt.Errorf("invalid request id")
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.findByRequestIDLocked(requestID)
}

func (s *Store) Save(job testtarget.Job) error {
	if err := validateJobID(job.JobID); err != nil {
		return err
	}
	if err := validateIdempotency(job.RequestID, job.InputDigest); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	existing, err := s.readLocked(job.JobID)
	if err != nil {
		return err
	}
	if existing.RequestID != job.RequestID || existing.InputDigest != job.InputDigest {
		return fmt.Errorf("job idempotency fields are immutable")
	}
	unchanged := equalExceptUpdatedAt(existing, job)
	if existing.State.Terminal() && !unchanged {
		return fmt.Errorf("terminal job %q is immutable", job.JobID)
	}
	if unchanged {
		return nil
	}
	job.UpdatedAt = s.now().UTC()
	return s.writeLocked(job)
}

func (s *Store) Get(jobID string) (testtarget.Job, error) {
	if err := validateJobID(jobID); err != nil {
		return testtarget.Job{}, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.readLocked(jobID)
}

func (s *Store) List() (testtarget.JobScan, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	entries, err := os.ReadDir(s.root)
	if err != nil {
		return testtarget.JobScan{}, fmt.Errorf("list jobs: %w", err)
	}
	jobs := make([]testtarget.Job, 0, len(entries))
	issues := make([]testtarget.ListIssue, 0)
	for _, entry := range entries {
		if !entry.IsDir() || !jobIDPattern.MatchString(entry.Name()) {
			continue
		}
		job, err := s.readLocked(entry.Name())
		if err != nil {
			issues = append(issues, testtarget.ListIssue{
				JobID:   entry.Name(),
				Code:    testtarget.IssueCorruptJobRecord,
				Message: "job record is missing, unreadable, or invalid",
				Path:    filepath.Join(s.jobDir(entry.Name()), "job.json"),
			})
			continue
		}
		jobs = append(jobs, job)
	}
	sort.Slice(jobs, func(i, j int) bool {
		if jobs[i].CreatedAt.Equal(jobs[j].CreatedAt) {
			return jobs[i].JobID < jobs[j].JobID
		}
		return jobs[i].CreatedAt.Before(jobs[j].CreatedAt)
	})
	sort.Slice(issues, func(i, j int) bool {
		return issueLess(issues[i], issues[j])
	})
	return testtarget.JobScan{Jobs: jobs, Issues: issues}, nil
}

func (s *Store) InterruptRunning(now time.Time) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	entries, err := os.ReadDir(s.root)
	if err != nil {
		return nil, fmt.Errorf("list jobs: %w", err)
	}
	var interrupted []string
	for _, entry := range entries {
		if !entry.IsDir() || !jobIDPattern.MatchString(entry.Name()) {
			continue
		}
		job, err := s.readLocked(entry.Name())
		if err != nil {
			return nil, fmt.Errorf("read job %s: %w", entry.Name(), err)
		}
		if job.State != testtarget.StateRunning {
			continue
		}
		finished := now.UTC()
		job.State = testtarget.StateInterrupted
		job.Stage = testtarget.StageFinished
		job.FinishedAt = &finished
		job.UpdatedAt = finished
		job.Error = &testtarget.JobError{
			Code:    testtarget.ErrorInterrupted,
			Message: "service restarted while test was running",
		}
		if err := s.writeLocked(job); err != nil {
			return nil, fmt.Errorf("interrupt job %s: %w", job.JobID, err)
		}
		interrupted = append(interrupted, job.JobID)
	}
	sort.Strings(interrupted)
	return interrupted, nil
}

func (s *Store) JobDir(jobID string) (string, error) {
	if err := validateJobID(jobID); err != nil {
		return "", err
	}
	return s.jobDir(jobID), nil
}

func (s *Store) LogPath(jobID string) (string, error) {
	dir, err := s.JobDir(jobID)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "test.log"), nil
}

func (s *Store) writeLocked(job testtarget.Job) error {
	data, err := json.MarshalIndent(job, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal job: %w", err)
	}
	data = append(data, '\n')

	dir := s.jobDir(job.JobID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create job directory: %w", err)
	}
	temp, err := os.CreateTemp(dir, ".job-*.tmp")
	if err != nil {
		return fmt.Errorf("create temporary job record: %w", err)
	}
	tempPath := temp.Name()
	defer os.Remove(tempPath)

	if err := temp.Chmod(0o600); err != nil {
		temp.Close()
		return fmt.Errorf("set temporary job permissions: %w", err)
	}
	if _, err := temp.Write(data); err != nil {
		temp.Close()
		return fmt.Errorf("write temporary job record: %w", err)
	}
	if err := temp.Sync(); err != nil {
		temp.Close()
		return fmt.Errorf("sync temporary job record: %w", err)
	}
	if err := temp.Close(); err != nil {
		return fmt.Errorf("close temporary job record: %w", err)
	}
	if err := os.Rename(tempPath, filepath.Join(dir, "job.json")); err != nil {
		return fmt.Errorf("replace job record: %w", err)
	}
	return nil
}

func (s *Store) readLocked(jobID string) (testtarget.Job, error) {
	data, err := os.ReadFile(filepath.Join(s.jobDir(jobID), "job.json"))
	if errors.Is(err, os.ErrNotExist) {
		return testtarget.Job{}, os.ErrNotExist
	}
	if err != nil {
		return testtarget.Job{}, fmt.Errorf("read job record: %w", err)
	}
	var job testtarget.Job
	if err := json.Unmarshal(data, &job); err != nil {
		return testtarget.Job{}, fmt.Errorf("decode job record: %w", err)
	}
	if job.JobID != jobID {
		return testtarget.Job{}, fmt.Errorf("job record id mismatch")
	}
	if err := validateIdempotency(job.RequestID, job.InputDigest); err != nil {
		return testtarget.Job{}, fmt.Errorf("invalid job idempotency fields: %w", err)
	}
	return job, nil
}

func (s *Store) findByRequestIDLocked(requestID string) (testtarget.Job, error) {
	entries, err := os.ReadDir(s.root)
	if err != nil {
		return testtarget.Job{}, fmt.Errorf("list jobs: %w", err)
	}
	var found *testtarget.Job
	for _, entry := range entries {
		if !entry.IsDir() || !jobIDPattern.MatchString(entry.Name()) {
			continue
		}
		job, err := s.readLocked(entry.Name())
		if err != nil {
			return testtarget.Job{}, fmt.Errorf("read job %s: %w", entry.Name(), err)
		}
		if job.RequestID != requestID {
			continue
		}
		if found != nil {
			return testtarget.Job{}, fmt.Errorf("duplicate request id %q", requestID)
		}
		copy := job
		found = &copy
	}
	if found == nil {
		return testtarget.Job{}, os.ErrNotExist
	}
	return *found, nil
}

func (s *Store) jobDir(jobID string) string {
	return filepath.Join(s.root, jobID)
}

func validateJobID(jobID string) error {
	if !jobIDPattern.MatchString(jobID) || strings.Contains(jobID, "..") {
		return fmt.Errorf("invalid job id")
	}
	return nil
}

func validateIdempotency(requestID, inputDigest string) error {
	if requestID == "" && inputDigest == "" {
		return nil
	}
	if !requestIDPattern.MatchString(requestID) {
		return fmt.Errorf("invalid request id")
	}
	if !digestPattern.MatchString(inputDigest) {
		return fmt.Errorf("invalid input digest")
	}
	return nil
}

func equalExceptUpdatedAt(left, right testtarget.Job) bool {
	left.UpdatedAt = time.Time{}
	right.UpdatedAt = time.Time{}
	return reflect.DeepEqual(left, right)
}

func issueLess(left, right testtarget.ListIssue) bool {
	if left.JobID != right.JobID {
		return left.JobID < right.JobID
	}
	if left.Code != right.Code {
		return left.Code < right.Code
	}
	return left.Path < right.Path
}
