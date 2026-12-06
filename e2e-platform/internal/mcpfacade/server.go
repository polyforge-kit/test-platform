package mcpfacade

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/xt-line/polyforge-kit/test-platform/e2e-platform/internal/testtarget"
)

type TestService interface {
	Start(ctx context.Context, request testtarget.StartRequest) (testtarget.StartResult, error)
	List(ctx context.Context, query testtarget.ListQuery) (testtarget.ListResult, error)
	Status(ctx context.Context, jobID string) (testtarget.StatusResult, error)
	Log(ctx context.Context, jobID string, after int64, limitBytes int) (testtarget.LogResult, error)
	Report(ctx context.Context, jobID string) (testtarget.Report, string, error)
}

type startInput struct {
	RequestID      *string `json:"request_id,omitempty" jsonschema:"optional idempotency key; 1-128 characters using letters, digits, period, underscore, colon, or hyphen"`
	TargetID       string  `json:"target_id" jsonschema:"configured test target id"`
	ArtifactPath   string  `json:"artifact_path" jsonschema:"absolute local path to a validated build artifact"`
	ArtifactSHA256 string  `json:"artifact_sha256" jsonschema:"SHA-256 of the artifact as 64 hexadecimal characters"`
}

type startOutput struct {
	JobID     string    `json:"job_id"`
	RequestID string    `json:"request_id,omitempty"`
	State     string    `json:"state"`
	CreatedAt time.Time `json:"created_at"`
	Reused    bool      `json:"reused"`
}

type jobInput struct {
	JobID string `json:"job_id" jsonschema:"test job id returned by test.start"`
}

type listInput struct {
	States   *[]string `json:"states,omitempty" jsonschema:"optional non-empty unique job states to include"`
	TargetID *string   `json:"target_id,omitempty" jsonschema:"optional exact historical test target id"`
	Limit    *int      `json:"limit,omitempty" jsonschema:"maximum items to return, from 1 through 100; defaults to 20"`
}

type logInput struct {
	JobID      string `json:"job_id" jsonschema:"test job id returned by test.start"`
	After      *int64 `json:"after,omitempty" jsonschema:"non-negative raw byte offset; defaults to 0"`
	LimitBytes *int   `json:"limit_bytes,omitempty" jsonschema:"maximum raw log bytes to read, from 1 through 262144; defaults to 65536"`
}

type reportOutput struct {
	ReportPath string            `json:"report_path"`
	Report     testtarget.Report `json:"report"`
}

const (
	defaultLogLimitBytes = 64 * 1024
	maxLogLimitBytes     = 256 * 1024
)

func New(service TestService) http.Handler {
	server := mcp.NewServer(&mcp.Implementation{
		Name:    "polyforge-test-platform",
		Version: "0.1.0",
	}, nil)

	startSchema := mustSchema[startInput]()
	requestIDSchema := startSchema.Properties["request_id"]
	requestIDMinLength, requestIDMaxLength := 1, 128
	requestIDSchema.MinLength = &requestIDMinLength
	requestIDSchema.MaxLength = &requestIDMaxLength
	requestIDSchema.Pattern = `^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`
	server.AddTool(&mcp.Tool{
		Name:        "test.start",
		Title:       "Start an end-to-end test",
		Description: "Start one test job for a configured target and artifact. Calls with request_id are idempotent for identical normalized input; calls without it create a new job.",
		Annotations: &mcp.ToolAnnotations{
			IdempotentHint: false,
			ReadOnlyHint:   false,
		},
		InputSchema:  startSchema,
		OutputSchema: mustSchema[startOutput](),
	}, func(ctx context.Context, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var input startInput
		if err := decodeInput(request.Params.Arguments, &input); err != nil {
			return errorResult(toolError(testtarget.ErrorInvalidArgument, "invalid test.start arguments")), nil
		}
		switch {
		case strings.TrimSpace(input.TargetID) == "":
			return errorResult(toolError(testtarget.ErrorInvalidArgument, "target_id is required")), nil
		case strings.TrimSpace(input.ArtifactPath) == "":
			return errorResult(toolError(testtarget.ErrorInvalidArgument, "artifact_path is required")), nil
		case strings.TrimSpace(input.ArtifactSHA256) == "":
			return errorResult(toolError(testtarget.ErrorInvalidArgument, "artifact_sha256 is required")), nil
		case input.RequestID != nil && strings.TrimSpace(*input.RequestID) == "":
			return errorResult(toolError(testtarget.ErrorInvalidArgument, "request_id must not be empty when provided")), nil
		}
		requestID := ""
		if input.RequestID != nil {
			requestID = *input.RequestID
		}
		started, err := service.Start(ctx, testtarget.StartRequest{
			RequestID:      requestID,
			TargetID:       input.TargetID,
			ArtifactPath:   input.ArtifactPath,
			ArtifactSHA256: input.ArtifactSHA256,
		})
		if err != nil {
			return errorResult(mapError(err)), nil
		}
		return structuredResult(startOutput{
			JobID:     started.Job.JobID,
			RequestID: started.Job.RequestID,
			State:     string(started.Job.State),
			CreatedAt: started.Job.CreatedAt,
			Reused:    started.Reused,
		})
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

	logSchema := mustSchema[logInput]()
	afterSchema := logSchema.Properties["after"]
	limitSchema := logSchema.Properties["limit_bytes"]
	zero, one, maxLog := float64(0), float64(1), float64(maxLogLimitBytes)
	afterSchema.Minimum = &zero
	limitSchema.Minimum = &one
	limitSchema.Maximum = &maxLog
	server.AddTool(&mcp.Tool{
		Name:        "test.log",
		Title:       "Read test log bytes",
		Description: "Read a bounded, redacted chunk of a test job log. The byte cursor is observational only and is never a source of job status.",
		Annotations: &mcp.ToolAnnotations{
			IdempotentHint: true,
			ReadOnlyHint:   true,
		},
		InputSchema:  logSchema,
		OutputSchema: mustSchema[testtarget.LogResult](),
	}, func(ctx context.Context, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var input logInput
		if err := decodeInput(request.Params.Arguments, &input); err != nil {
			return errorResult(toolError(testtarget.ErrorInvalidArgument, "invalid test.log arguments")), nil
		}
		if strings.TrimSpace(input.JobID) == "" {
			return errorResult(toolError(testtarget.ErrorInvalidArgument, "job_id is required")), nil
		}
		after := int64(0)
		if input.After != nil {
			after = *input.After
		}
		limitBytes := defaultLogLimitBytes
		if input.LimitBytes != nil {
			limitBytes = *input.LimitBytes
		}
		result, err := service.Log(ctx, input.JobID, after, limitBytes)
		if err != nil {
			return errorResult(mapError(err)), nil
		}
		return structuredResult(result)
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

func mustSchema[T any]() *jsonschema.Schema {
	schema, err := jsonschema.For[T](nil)
	if err != nil {
		panic(fmt.Sprintf("infer MCP schema: %v", err))
	}
	return schema
}

func decodeInput(data []byte, output any) error {
	if len(data) == 0 {
		data = []byte(`{}`)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(output); err != nil {
		return err
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return fmt.Errorf("arguments contain trailing data")
	}
	return nil
}

func structuredResult(output any) (*mcp.CallToolResult, error) {
	data, err := json.Marshal(output)
	if err != nil {
		return nil, fmt.Errorf("marshal tool output: %w", err)
	}
	return &mcp.CallToolResult{
		Content:           []mcp.Content{&mcp.TextContent{Text: string(data)}},
		StructuredContent: json.RawMessage(data),
	}, nil
}

func errorResult(err error) *mcp.CallToolResult {
	result := &mcp.CallToolResult{}
	result.SetError(err)
	return result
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
