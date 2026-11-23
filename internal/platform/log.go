package platform

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"

	"github.com/xt-line/polyforge-kit/test-platform/e2e-platform/internal/testtarget"
)

const (
	DefaultLogLimitBytes = 64 * 1024
	MaxLogLimitBytes     = 256 * 1024
)

var credentialAssignmentPattern = regexp.MustCompile(`(?i)(["']?)(token|secret|password|credential|private[_-]?key|api[_-]?key|access[_-]?key|client[_-]?secret)(["']?)([[:space:]]*[:=][[:space:]]*)("[^"]*"|'[^']*'|[^[:space:],;]+)`)
var authorizationPattern = regexp.MustCompile(`(?i)(authorization[[:space:]]*:[[:space:]]*)(bearer[[:space:]]+)?[^[:space:],;]+`)

func (s *Service) Log(_ context.Context, jobID string, after int64, limitBytes int) (testtarget.LogResult, error) {
	jobID = strings.TrimSpace(jobID)
	if jobID == "" {
		return testtarget.LogResult{}, invalidArgument("job_id is required")
	}
	if after < 0 {
		return testtarget.LogResult{}, &testtarget.TestError{
			Code:    testtarget.ErrorInvalidLogOffset,
			Message: "after must be a non-negative byte offset",
		}
	}
	if limitBytes < 1 || limitBytes > MaxLogLimitBytes {
		return testtarget.LogResult{}, invalidArgument(fmt.Sprintf("limit_bytes must be between 1 and %d", MaxLogLimitBytes))
	}
	if _, err := s.jobs.Get(jobID); errors.Is(err, os.ErrNotExist) {
		return testtarget.LogResult{}, &testtarget.TestError{
			Code:    testtarget.ErrorJobNotFound,
			Message: fmt.Sprintf("job %q was not found", jobID),
		}
	} else if err != nil {
		return testtarget.LogResult{}, internalError("could not read the test job", err)
	}
	path, err := s.jobs.LogPath(jobID)
	if err != nil {
		return testtarget.LogResult{}, internalError("could not resolve the test log path", err)
	}
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return testtarget.LogResult{}, &testtarget.TestError{
			Code:    testtarget.ErrorLogNotReady,
			Message: fmt.Sprintf("log for job %q is not ready", jobID),
		}
	}
	if err != nil {
		return testtarget.LogResult{}, internalError("could not open the test log", err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return testtarget.LogResult{}, internalError("could not inspect the test log", err)
	}
	if !info.Mode().IsRegular() {
		return testtarget.LogResult{}, internalError("test log is not a regular file", nil)
	}
	if after > info.Size() {
		return testtarget.LogResult{}, &testtarget.TestError{
			Code:    testtarget.ErrorInvalidLogOffset,
			Message: fmt.Sprintf("after %d exceeds current log size %d", after, info.Size()),
		}
	}
	remaining := info.Size() - after
	readSize := min(int64(limitBytes), remaining)
	data := make([]byte, int(readSize))
	n, err := file.ReadAt(data, after)
	if err != nil && !errors.Is(err, io.EOF) {
		return testtarget.LogResult{}, internalError("could not read the test log", err)
	}
	data = data[:n]
	next := after + int64(n)
	eof := next >= info.Size()
	startMidLine := false
	if after > 0 {
		var previous [1]byte
		if _, err := file.ReadAt(previous[:], after-1); err != nil {
			return testtarget.LogResult{}, internalError("could not inspect the test log cursor", err)
		}
		startMidLine = previous[0] != '\n'
	}
	endMidLine := !eof && len(data) > 0 && data[len(data)-1] != '\n'
	data = redactPartialLines(data, startMidLine, endMidLine)
	text := strings.ToValidUTF8(string(data), "\uFFFD")
	text = credentialAssignmentPattern.ReplaceAllString(text, `${1}${2}${3}${4}[REDACTED]`)
	text = authorizationPattern.ReplaceAllString(text, `${1}[REDACTED]`)
	return testtarget.LogResult{
		Text:      text,
		NextAfter: next,
		EOF:       eof,
		Truncated: !eof,
	}, nil
}

func redactPartialLines(data []byte, startMidLine, endMidLine bool) []byte {
	if len(data) == 0 || (!startMidLine && !endMidLine) {
		return data
	}
	const marker = "[REDACTED PARTIAL LINE]"
	firstNewline := -1
	for i, value := range data {
		if value == '\n' {
			if firstNewline < 0 {
				firstNewline = i
			}
		}
	}
	if startMidLine && endMidLine && firstNewline < 0 {
		return []byte(marker)
	}
	result := append([]byte(nil), data...)
	if startMidLine {
		if firstNewline < 0 {
			result = []byte(marker)
		} else {
			result = append([]byte(marker), result[firstNewline:]...)
		}
	}
	if endMidLine {
		lastNewline := -1
		for i, value := range result {
			if value == '\n' {
				lastNewline = i
			}
		}
		if lastNewline < 0 {
			result = []byte(marker)
		} else {
			result = append(result[:lastNewline+1], []byte(marker)...)
		}
	}
	return result
}
