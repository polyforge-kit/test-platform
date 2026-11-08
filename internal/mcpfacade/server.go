package mcpfacade

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/xt-line/polyforge-kit/test-platform/e2e-platform/internal/testtarget"
)

type TestService interface {
	Start(ctx context.Context, targetID, artifactPath, artifactSHA256 string) (testtarget.Job, error)
	List(ctx context.Context, query testtarget.ListQuery) (testtarget.ListResult, error)
	Status(ctx context.Context, jobID string) (testtarget.StatusResult, error)
	Report(ctx context.Context, jobID string) (testtarget.Report, string, error)
}

type startInput struct {
	TargetID       string `json:"target_id" jsonschema:"configured test target id"`
	ArtifactPath   string `json:"artifact_path" jsonschema:"absolute local path to a validated build artifact"`
	ArtifactSHA256 string `json:"artifact_sha256" jsonschema:"SHA-256 of the artifact as 64 hexadecimal characters"`
}

type startOutput struct {
	JobID     string    `json:"job_id"`
	State     string    `json:"state"`
	CreatedAt time.Time `json:"created_at"`
}

type jobInput struct {
	JobID string `json:"job_id" jsonschema:"test job id returned by test.start"`
}

type listInput struct {
	States   *[]string `json:"states,omitempty" jsonschema:"optional non-empty unique job states to include"`
	TargetID *string   `json:"target_id,omitempty" jsonschema:"optional exact historical test target id"`
	Limit    *int      `json:"limit,omitempty" jsonschema:"maximum items to return, from 1 through 100; defaults to 20"`
}

type reportOutput struct {
	ReportPath string            `json:"report_path"`
	Report     testtarget.Report `json:"report"`
}

func New(service TestService) http.Handler {
	server := mcp.NewServer(&mcp.Implementation{
		Name:    "polyforge-test-platform",
		Version: "0.1.0",
	}, nil)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "test.start",
		Title:       "Start an end-to-end test",
		Description: "Start one test job for a configured target and artifact. This operation is not idempotent.",
		Annotations: &mcp.ToolAnnotations{
			IdempotentHint: false,
			ReadOnlyHint:   false,
		},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input startInput) (*mcp.CallToolResult, startOutput, error) {
		switch {
		case strings.TrimSpace(input.TargetID) == "":
			return nil, startOutput{}, toolError(testtarget.ErrorInvalidArgument, "target_id is required")
		case strings.TrimSpace(input.ArtifactPath) == "":
			return nil, startOutput{}, toolError(testtarget.ErrorInvalidArgument, "artifact_path is required")
		case strings.TrimSpace(input.ArtifactSHA256) == "":
			return nil, startOutput{}, toolError(testtarget.ErrorInvalidArgument, "artifact_sha256 is required")
		}
		job, err := service.Start(ctx, input.TargetID, input.ArtifactPath, input.ArtifactSHA256)
		if err != nil {
			return nil, startOutput{}, mapError(err)
		}
		return nil, startOutput{
			JobID:     job.JobID,
			State:     string(job.State),
			CreatedAt: job.CreatedAt,
		}, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "test.list",
		Title:       "List recent test jobs",
		Description: "Read recent test jobs with optional state and target filters. This operation does not require a job id.",
		Annotations: &mcp.ToolAnnotations{
			IdempotentHint: true,
			ReadOnlyHint:   true,
		},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input listInput) (*mcp.CallToolResult, testtarget.ListResult, error) {
		query := testtarget.ListQuery{TargetID: input.TargetID, Limit: input.Limit}
		if input.States != nil {
			states := make([]testtarget.State, len(*input.States))
			for i, state := range *input.States {
				states[i] = testtarget.State(state)
			}
			query.States = &states
		}
		result, err := service.List(ctx, query)
		if err != nil {
			return nil, testtarget.ListResult{}, mapError(err)
		}
		return nil, result, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "test.status",
		Title:       "Get test status",
		Description: "Read the current state, stage, error, and report summary of a test job.",
		Annotations: &mcp.ToolAnnotations{
			IdempotentHint: true,
			ReadOnlyHint:   true,
		},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input jobInput) (*mcp.CallToolResult, testtarget.StatusResult, error) {
		if strings.TrimSpace(input.JobID) == "" {
			return nil, testtarget.StatusResult{}, toolError(testtarget.ErrorInvalidArgument, "job_id is required")
		}
		status, err := service.Status(ctx, input.JobID)
		if err != nil {
			return nil, testtarget.StatusResult{}, mapError(err)
		}
		return nil, status, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "test.report",
		Title:       "Get test report",
		Description: "Read the persisted report and local report path for a completed test job.",
		Annotations: &mcp.ToolAnnotations{
			IdempotentHint: true,
			ReadOnlyHint:   true,
		},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input jobInput) (*mcp.CallToolResult, reportOutput, error) {
		if strings.TrimSpace(input.JobID) == "" {
			return nil, reportOutput{}, toolError(testtarget.ErrorInvalidArgument, "job_id is required")
		}
		report, path, err := service.Report(ctx, input.JobID)
		if err != nil {
			return nil, reportOutput{}, mapError(err)
		}
		return nil, reportOutput{ReportPath: path, Report: report}, nil
	})

	return mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return server },
		nil,
	)
}

func mapError(err error) error {
	var coded testtarget.CodedError
	if !errors.As(err, &coded) {
		return toolError(testtarget.ErrorInternal, "internal test platform error")
	}
	code := coded.ErrorCode()
	if code == "" {
		code = testtarget.ErrorInternal
	}
	if code == testtarget.ErrorInternal {
		return toolError(code, "internal test platform error")
	}
	message := coded.Error()
	if strings.TrimSpace(message) == "" {
		message = "test request failed"
	}
	return toolError(code, message)
}

func toolError(code, message string) error {
	return fmt.Errorf("%s: %s", code, message)
}
