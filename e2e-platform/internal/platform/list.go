package platform

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/xt-line/polyforge-kit/test-platform/e2e-platform/internal/testtarget"
)

func (s *Service) List(_ context.Context, query testtarget.ListQuery) (testtarget.ListResult, error) {
	states, targetID, limit, err := validateListQuery(query)
	if err != nil {
		return testtarget.ListResult{}, err
	}
	scan, err := s.jobs.List()
	if err != nil {
		return testtarget.ListResult{}, internalError("could not list test jobs", err)
	}

	filtered := make([]testtarget.Job, 0, len(scan.Jobs))
	for _, job := range scan.Jobs {
		if len(states) > 0 && !states[job.State] {
			continue
		}
		if targetID != "" && job.TargetID != targetID {
			continue
		}
		filtered = append(filtered, job)
	}
	sort.Slice(filtered, func(i, j int) bool {
		leftUpdated := effectiveUpdatedAt(filtered[i])
		rightUpdated := effectiveUpdatedAt(filtered[j])
		if !leftUpdated.Equal(rightUpdated) {
			return leftUpdated.After(rightUpdated)
		}
		if !filtered[i].CreatedAt.Equal(filtered[j].CreatedAt) {
			return filtered[i].CreatedAt.After(filtered[j].CreatedAt)
		}
		return filtered[i].JobID > filtered[j].JobID
	})

	result := testtarget.ListResult{
		Items:   make([]testtarget.ListItem, 0, min(limit, len(filtered))),
		HasMore: len(filtered) > limit,
		Issues:  make([]testtarget.ListIssue, len(scan.Issues)),
	}
	copy(result.Issues, scan.Issues)
	if len(filtered) > limit {
		filtered = filtered[:limit]
	}
	for _, job := range filtered {
		item, issues, err := s.listItem(job)
		if err != nil {
			return testtarget.ListResult{}, err
		}
		result.Items = append(result.Items, item)
		result.Issues = append(result.Issues, issues...)
	}
	sort.Slice(result.Issues, func(i, j int) bool {
		left, right := result.Issues[i], result.Issues[j]
		if left.JobID != right.JobID {
			return left.JobID < right.JobID
		}
		if left.Code != right.Code {
			return left.Code < right.Code
		}
		return left.Path < right.Path
	})
	return result, nil
}

func (s *Service) listItem(job testtarget.Job) (testtarget.ListItem, []testtarget.ListIssue, error) {
	dir, err := s.jobs.JobDir(job.JobID)
	if err != nil {
		return testtarget.ListItem{}, nil, internalError("could not resolve the job record path", err)
	}
	evidence := []testtarget.EvidenceRef{{
		Kind: "job_record",
		Path: filepath.Join(dir, "job.json"),
	}}
	var summary *testtarget.ReportSummary
	issues := make([]testtarget.ListIssue, 0, 1)
	report, reportErr := s.reports.Get(job.JobID)
	if reportErr == nil {
		copied := report.Summary
		summary = &copied
		path, pathErr := s.reports.ReportPath(job.JobID)
		if pathErr != nil {
			return testtarget.ListItem{}, nil, internalError("could not resolve the test report path", pathErr)
		}
		evidence = append(evidence, testtarget.EvidenceRef{Kind: "report", Path: path})
	} else if !errors.Is(reportErr, os.ErrNotExist) {
		path, pathErr := s.reports.ReportPath(job.JobID)
		if pathErr != nil {
			return testtarget.ListItem{}, nil, internalError("could not resolve the corrupt report path", pathErr)
		}
		issues = append(issues, testtarget.ListIssue{
			JobID:   job.JobID,
			Code:    testtarget.IssueCorruptReportRecord,
			Message: "report record is unreadable or invalid",
			Path:    path,
		})
	}
	logPath, err := s.jobs.LogPath(job.JobID)
	if err != nil {
		return testtarget.ListItem{}, nil, internalError("could not resolve the test log path", err)
	}
	logExists, err := regularFileExists(logPath)
	if err != nil {
		return testtarget.ListItem{}, nil, internalError("could not inspect the test log", err)
	}
	if logExists {
		evidence = append(evidence, testtarget.EvidenceRef{Kind: "test_log", Path: logPath})
	}

	return testtarget.ListItem{
		JobID:          job.JobID,
		TargetID:       job.TargetID,
		ArtifactSHA256: job.Artifact.SHA256,
		State:          job.State,
		Stage:          job.Stage,
		Error:          job.Error,
		ReportSummary:  summary,
		CreatedAt:      job.CreatedAt,
		StartedAt:      job.StartedAt,
		FinishedAt:     job.FinishedAt,
		UpdatedAt:      effectiveUpdatedAt(job),
		EvidenceRefs:   evidence,
	}, issues, nil
}

func validateListQuery(query testtarget.ListQuery) (map[testtarget.State]bool, string, int, error) {
	states := make(map[testtarget.State]bool)
	if query.States != nil {
		if len(*query.States) == 0 {
			return nil, "", 0, invalidArgument("states must not be empty when provided")
		}
		for _, state := range *query.States {
			if !validListState(state) {
				return nil, "", 0, invalidArgument(fmt.Sprintf("state %q is invalid", state))
			}
			if states[state] {
				return nil, "", 0, invalidArgument(fmt.Sprintf("state %q is duplicated", state))
			}
			states[state] = true
		}
	}
	targetID := ""
	if query.TargetID != nil {
		targetID = strings.TrimSpace(*query.TargetID)
		if targetID == "" {
			return nil, "", 0, invalidArgument("target_id must not be empty when provided")
		}
	}
	limit := 20
	if query.Limit != nil {
		limit = *query.Limit
		if limit < 1 || limit > 100 {
			return nil, "", 0, invalidArgument("limit must be between 1 and 100")
		}
	}
	return states, targetID, limit, nil
}

func validListState(state testtarget.State) bool {
	switch state {
	case testtarget.StateRunning, testtarget.StateSucceeded, testtarget.StateFailed, testtarget.StateInterrupted:
		return true
	default:
		return false
	}
}

func effectiveUpdatedAt(job testtarget.Job) time.Time {
	if !job.UpdatedAt.IsZero() {
		return job.UpdatedAt
	}
	if job.FinishedAt != nil {
		return *job.FinishedAt
	}
	if job.StartedAt != nil {
		return *job.StartedAt
	}
	return job.CreatedAt
}

func regularFileExists(path string) (bool, error) {
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return info.Mode().IsRegular(), nil
}
