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
	lastQuery testtarget.ListQuery
}

func (s *fakeTestService) Start(context.Context, string, string, string) (testtarget.Job, error) {
	return testtarget.Job{}, fmt.Errorf("not implemented")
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
	var listTool *mcp.Tool
	for _, tool := range listed.Tools {
		names = append(names, tool.Name)
		if tool.Name == "test.list" {
			listTool = tool
		}
	}
	sort.Strings(names)
	if got, want := strings.Join(names, ","), "test.list,test.report,test.start,test.status"; got != want {
		t.Fatalf("tool names = %q, want %q", got, want)
	}
	if listTool == nil || listTool.Annotations == nil || !listTool.Annotations.ReadOnlyHint || !listTool.Annotations.IdempotentHint {
		t.Fatalf("test.list annotations = %+v", listTool)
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
