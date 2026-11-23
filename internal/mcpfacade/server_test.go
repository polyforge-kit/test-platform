package mcpfacade

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/xt-line/polyforge-kit/test-platform/e2e-platform/internal/testtarget"
)

type fakeTestService struct {
	lastStart testtarget.StartRequest
	lastQuery testtarget.ListQuery
	startErr  error
	logErr    error
	lastLog   struct {
		jobID      string
		after      int64
		limitBytes int
	}
}

func (s *fakeTestService) Start(_ context.Context, request testtarget.StartRequest) (testtarget.StartResult, error) {
	s.lastStart = request
	if s.startErr != nil {
		return testtarget.StartResult{}, s.startErr
	}
	created := time.Date(2026, 11, 23, 8, 0, 0, 0, time.UTC)
	return testtarget.StartResult{
		Job: testtarget.Job{
			JobID:     "job-start01",
			RequestID: request.RequestID,
			State:     testtarget.StateRunning,
			CreatedAt: created,
		},
		Reused: request.RequestID != "",
	}, nil
}

func (s *fakeTestService) List(_ context.Context, query testtarget.ListQuery) (testtarget.ListResult, error) {
	s.lastQuery = query
	if query.States != nil && len(*query.States) == 0 {
		return testtarget.ListResult{}, &testtarget.TestError{
			Code:    testtarget.ErrorInvalidArgument,
			Message: "states must not be empty when provided",
		}
	}
	now := time.Date(2026, 11, 8, 8, 30, 0, 0, time.UTC)
	return testtarget.ListResult{
		Items: []testtarget.ListItem{{
			JobID:          "job-failed01",
			TargetID:       "macos-electron",
			ArtifactSHA256: "abc123",
			State:          testtarget.StateFailed,
			Stage:          testtarget.StageFinished,
			CreatedAt:      now.Add(-time.Minute),
			UpdatedAt:      now,
			EvidenceRefs: []testtarget.EvidenceRef{{
				Kind: "job_record",
				Path: "/tmp/jobs/job-failed01/job.json",
			}},
		}},
		HasMore: true,
		Issues:  []testtarget.ListIssue{},
	}, nil
}

func (s *fakeTestService) Status(context.Context, string) (testtarget.StatusResult, error) {
	return testtarget.StatusResult{}, fmt.Errorf("not implemented")
}

func (s *fakeTestService) Log(_ context.Context, jobID string, after int64, limitBytes int) (testtarget.LogResult, error) {
	s.lastLog.jobID = jobID
	s.lastLog.after = after
	s.lastLog.limitBytes = limitBytes
	if after < 0 {
		return testtarget.LogResult{}, &testtarget.TestError{
			Code:    testtarget.ErrorInvalidLogOffset,
			Message: "after must be non-negative",
		}
	}
	if s.logErr != nil {
		return testtarget.LogResult{}, s.logErr
	}
	return testtarget.LogResult{Text: "hello", NextAfter: after + 5, EOF: true}, nil
}

func (s *fakeTestService) Report(context.Context, string) (testtarget.Report, string, error) {
	return testtarget.Report{}, "", fmt.Errorf("not implemented")
}

func TestListToolCatalogAndStructuredCall(t *testing.T) {
	service := &fakeTestService{}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	server := httptest.NewServer(New(service))
	defer server.Close()

	client := mcp.NewClient(&mcp.Implementation{Name: "mcpfacade-test", Version: "1.0.0"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: server.URL + "/mcp"}, nil)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer session.Close()

	listed, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("tools/list: %v", err)
	}
	names := make([]string, 0, len(listed.Tools))
	var startTool *mcp.Tool
	var listTool *mcp.Tool
	var logTool *mcp.Tool
	for _, tool := range listed.Tools {
		names = append(names, tool.Name)
		if tool.Name == "test.start" {
			startTool = tool
		}
		if tool.Name == "test.list" {
			listTool = tool
		}
		if tool.Name == "test.log" {
			logTool = tool
		}
	}
	sort.Strings(names)
	if got, want := strings.Join(names, ","), "test.list,test.log,test.report,test.start,test.status"; got != want {
		t.Fatalf("tool names = %q, want %q", got, want)
	}
	if listTool == nil || listTool.Annotations == nil || !listTool.Annotations.ReadOnlyHint || !listTool.Annotations.IdempotentHint {
		t.Fatalf("test.list annotations = %+v", listTool)
	}
	if logTool == nil || logTool.Annotations == nil || !logTool.Annotations.ReadOnlyHint || !logTool.Annotations.IdempotentHint {
		t.Fatalf("test.log annotations = %+v", logTool)
	}
	startSchema, err := json.Marshal(startTool.InputSchema)
	if err != nil {
		t.Fatalf("marshal test.start schema: %v", err)
	}
	for _, constraint := range []string{`"maxLength":128`, `"minLength":1`, `"pattern":"^[A-Za-z0-9]`} {
		if !strings.Contains(string(startSchema), constraint) {
			t.Fatalf("test.start schema lacks %s: %s", constraint, startSchema)
		}
	}
	logSchema, err := json.Marshal(logTool.InputSchema)
	if err != nil {
		t.Fatalf("marshal test.log schema: %v", err)
	}
	if strings.Contains(string(logSchema), `"path"`) {
		t.Fatalf("test.log schema exposes a path field: %s", logSchema)
	}
	for _, constraint := range []string{`"minimum":0`, `"minimum":1`, `"maximum":262144`} {
		if !strings.Contains(string(logSchema), constraint) {
			t.Fatalf("test.log schema lacks %s: %s", constraint, logSchema)
		}
	}

	call, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "test.list",
		Arguments: map[string]any{
			"states":    []string{"failed"},
			"target_id": "macos-electron",
			"limit":     1,
		},
	})
	if err != nil {
		t.Fatalf("test.list call: %v", err)
	}
	if call.IsError {
		t.Fatalf("test.list error: %s", resultText(call))
	}
	raw, err := json.Marshal(call.StructuredContent)
	if err != nil {
		t.Fatalf("marshal structured content: %v", err)
	}
	var result testtarget.ListResult
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatalf("decode structured content: %v", err)
	}
	if len(result.Items) != 1 || result.Items[0].JobID != "job-failed01" || !result.HasMore {
		t.Fatalf("structured result = %+v", result)
	}
	if service.lastQuery.States == nil || len(*service.lastQuery.States) != 1 || (*service.lastQuery.States)[0] != testtarget.StateFailed {
		t.Fatalf("forwarded states = %+v", service.lastQuery.States)
	}
	if service.lastQuery.TargetID == nil || *service.lastQuery.TargetID != "macos-electron" {
		t.Fatalf("forwarded target_id = %+v", service.lastQuery.TargetID)
	}
	if service.lastQuery.Limit == nil || *service.lastQuery.Limit != 1 {
		t.Fatalf("forwarded limit = %+v", service.lastQuery.Limit)
	}
}

func TestStartAndLogOfficialClientContract(t *testing.T) {
	service := &fakeTestService{}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	server := httptest.NewServer(New(service))
	defer server.Close()

	client := mcp.NewClient(&mcp.Implementation{Name: "mcpfacade-test", Version: "1.0.0"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: server.URL + "/mcp"}, nil)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer session.Close()

	legacy, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "test.start",
		Arguments: map[string]any{
			"target_id":       "macos-electron",
			"artifact_path":   "/tmp/artifact.zip",
			"artifact_sha256": strings.Repeat("a", 64),
		},
	})
	if err != nil || legacy.IsError {
		t.Fatalf("legacy test.start call: err=%v result=%+v", err, legacy)
	}
	legacyRaw, err := json.Marshal(legacy.StructuredContent)
	if err != nil {
		t.Fatalf("marshal legacy start result: %v", err)
	}
	var legacyResult startOutput
	if err := json.Unmarshal(legacyRaw, &legacyResult); err != nil {
		t.Fatalf("decode legacy start result: %v", err)
	}
	if legacyResult.RequestID != "" || legacyResult.Reused {
		t.Fatalf("legacy start result = %+v", legacyResult)
	}

	started, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "test.start",
		Arguments: map[string]any{
			"request_id":      "pipeline-123:test",
			"target_id":       "macos-electron",
			"artifact_path":   "/tmp/artifact.zip",
			"artifact_sha256": strings.Repeat("a", 64),
		},
	})
	if err != nil {
		t.Fatalf("test.start call: %v", err)
	}
	if started.IsError {
		t.Fatalf("test.start error: %s", resultText(started))
	}
	var startResult startOutput
	raw, err := json.Marshal(started.StructuredContent)
	if err != nil {
		t.Fatalf("marshal start result: %v", err)
	}
	if err := json.Unmarshal(raw, &startResult); err != nil {
		t.Fatalf("decode start result: %v", err)
	}
	if startResult.JobID != "job-start01" || startResult.RequestID != "pipeline-123:test" || !startResult.Reused {
		t.Fatalf("start result = %+v", startResult)
	}
	if service.lastStart.RequestID != "pipeline-123:test" || service.lastStart.TargetID != "macos-electron" {
		t.Fatalf("forwarded start = %+v", service.lastStart)
	}

	logged, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "test.log",
		Arguments: map[string]any{
			"job_id":      "job-start01",
			"after":       7,
			"limit_bytes": 1024,
		},
	})
	if err != nil {
		t.Fatalf("test.log call: %v", err)
	}
	if logged.IsError {
		t.Fatalf("test.log error: %s", resultText(logged))
	}
	raw, err = json.Marshal(logged.StructuredContent)
	if err != nil {
		t.Fatalf("marshal log result: %v", err)
	}
	var logResult testtarget.LogResult
	if err := json.Unmarshal(raw, &logResult); err != nil {
		t.Fatalf("decode log result: %v", err)
	}
	if logResult.Text != "hello" || logResult.NextAfter != 12 || !logResult.EOF || logResult.Truncated {
		t.Fatalf("log result = %+v", logResult)
	}
	if service.lastLog.jobID != "job-start01" || service.lastLog.after != 7 || service.lastLog.limitBytes != 1024 {
		t.Fatalf("forwarded log = %+v", service.lastLog)
	}
}

func TestLogDefaultsOfficialClientContract(t *testing.T) {
	service := &fakeTestService{}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	server := httptest.NewServer(New(service))
	defer server.Close()
	client := mcp.NewClient(&mcp.Implementation{Name: "mcpfacade-test", Version: "1.0.0"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: server.URL + "/mcp"}, nil)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer session.Close()
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "test.log", Arguments: map[string]any{"job_id": "job-start01"}})
	if err != nil || result.IsError {
		t.Fatalf("test.log default call: err=%v result=%+v", err, result)
	}
	if service.lastLog.after != 0 || service.lastLog.limitBytes != 64*1024 {
		t.Fatalf("default log arguments = %+v", service.lastLog)
	}
}

func TestStableStartAndLogErrorsOfficialClientContract(t *testing.T) {
	service := &fakeTestService{}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	server := httptest.NewServer(New(service))
	defer server.Close()
	client := mcp.NewClient(&mcp.Implementation{Name: "mcpfacade-test", Version: "1.0.0"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: server.URL + "/mcp"}, nil)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer session.Close()

	service.startErr = &testtarget.TestError{Code: testtarget.ErrorIdempotencyConflict, Message: "request_id already has different input"}
	startResult, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "test.start",
		Arguments: map[string]any{
			"request_id":      "pipeline-123:test",
			"target_id":       "macos-electron",
			"artifact_path":   "/tmp/artifact.zip",
			"artifact_sha256": strings.Repeat("a", 64),
		},
	})
	if err != nil || !startResult.IsError || !strings.Contains(resultText(startResult), testtarget.ErrorIdempotencyConflict+":") {
		t.Fatalf("idempotency conflict: err=%v result=%+v text=%q", err, startResult, resultText(startResult))
	}

	logResult, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "test.log",
		Arguments: map[string]any{"job_id": "job-start01", "after": -1},
	})
	if err != nil || !logResult.IsError || !strings.Contains(resultText(logResult), testtarget.ErrorInvalidLogOffset+":") {
		t.Fatalf("invalid log offset: err=%v result=%+v text=%q", err, logResult, resultText(logResult))
	}
	pathResult, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "test.log",
		Arguments: map[string]any{
			"job_id": "job-start01",
			"path":   "/tmp/forbidden.log",
		},
	})
	if err != nil || !pathResult.IsError || !strings.Contains(resultText(pathResult), testtarget.ErrorInvalidArgument+":") {
		t.Fatalf("forbidden log path: err=%v result=%+v text=%q", err, pathResult, resultText(pathResult))
	}

	emptyRequestID, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "test.start",
		Arguments: map[string]any{
			"request_id":      "",
			"target_id":       "macos-electron",
			"artifact_path":   "/tmp/artifact.zip",
			"artifact_sha256": strings.Repeat("a", 64),
		},
	})
	if err != nil || !emptyRequestID.IsError || !strings.Contains(resultText(emptyRequestID), testtarget.ErrorInvalidArgument+":") {
		t.Fatalf("empty request id: err=%v result=%+v text=%q", err, emptyRequestID, resultText(emptyRequestID))
	}
}

func TestListToolPreservesEmptyStatesForValidation(t *testing.T) {
	service := &fakeTestService{}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	server := httptest.NewServer(New(service))
	defer server.Close()

	client := mcp.NewClient(&mcp.Implementation{Name: "mcpfacade-test", Version: "1.0.0"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: server.URL + "/mcp"}, nil)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer session.Close()

	result, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "test.list",
		Arguments: map[string]any{"states": []string{}},
	})
	if err != nil {
		t.Fatalf("test.list call: %v", err)
	}
	if !result.IsError || !strings.Contains(resultText(result), testtarget.ErrorInvalidArgument+":") {
		t.Fatalf("empty states result = %+v, text=%q", result, resultText(result))
	}
	if service.lastQuery.States == nil {
		t.Fatal("empty states was collapsed to omitted")
	}
}

func resultText(result *mcp.CallToolResult) string {
	for _, content := range result.Content {
		if text, ok := content.(*mcp.TextContent); ok {
			return text.Text
		}
	}
	return ""
}
