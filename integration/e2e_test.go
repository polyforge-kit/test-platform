package integration_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	_ "image/png"
	"io"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/xt-line/polyforge-kit/test-platform/e2e-platform/internal/app"
	"github.com/xt-line/polyforge-kit/test-platform/e2e-platform/internal/artifactinput"
	"github.com/xt-line/polyforge-kit/test-platform/e2e-platform/internal/jobstore"
	"github.com/xt-line/polyforge-kit/test-platform/e2e-platform/internal/mcpfacade"
	"github.com/xt-line/polyforge-kit/test-platform/e2e-platform/internal/platform"
	"github.com/xt-line/polyforge-kit/test-platform/e2e-platform/internal/plugins/macoselectron"
	"github.com/xt-line/polyforge-kit/test-platform/e2e-platform/internal/reportstore"
	"github.com/xt-line/polyforge-kit/test-platform/e2e-platform/internal/testtarget"
)

const (
	targetID                 = "macos-electron"
	environmentSentinelName  = "POLYFORGE_E2E_SENTINEL_SECRET"
	environmentSentinelValue = "sentinel-must-not-reach-child-or-persist"
)

type startResult struct {
	JobID     string    `json:"job_id"`
	State     string    `json:"state"`
	CreatedAt time.Time `json:"created_at"`
}

type jobError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type reportSummary struct {
	Passed int `json:"passed"`
	Failed int `json:"failed"`
	Errors int `json:"errors"`
}

type statusResult struct {
	JobID         string         `json:"job_id"`
	TargetID      string         `json:"target_id"`
	State         string         `json:"state"`
	Stage         string         `json:"stage"`
	CreatedAt     time.Time      `json:"created_at"`
	StartedAt     *time.Time     `json:"started_at"`
	FinishedAt    *time.Time     `json:"finished_at"`
	Error         *jobError      `json:"error"`
	ReportSummary *reportSummary `json:"report_summary"`
}

type assertion struct {
	Name       string `json:"name"`
	Status     string `json:"status"`
	DurationMS int64  `json:"duration_ms"`
	Message    string `json:"message"`
}

type report struct {
	Version  int    `json:"version"`
	JobID    string `json:"job_id"`
	TargetID string `json:"target_id"`
	PluginID string `json:"plugin_id"`
	State    string `json:"state"`
	Artifact struct {
		SHA256    string `json:"sha256"`
		SizeBytes int64  `json:"size_bytes"`
	} `json:"artifact"`
	StartedAt      time.Time     `json:"started_at"`
	FinishedAt     *time.Time    `json:"finished_at"`
	DurationMS     int64         `json:"duration_ms"`
	Summary        reportSummary `json:"summary"`
	Assertions     []assertion   `json:"assertions"`
	ScreenshotPath string        `json:"screenshot_path"`
	Error          *jobError     `json:"error"`
}

type reportOutput struct {
	ReportPath string `json:"report_path"`
	Report     report `json:"report"`
}

type electronMode struct {
	name                string
	runnerHidden        *bool
	windowAssertion     string
	windowMessage       string
	interactionMessage  string
	expectedRequestJSON any
}

// TestMCPMacOSElectronE2E 在 macOS 默认 hidden 模式下跑真实 Electron e2e。
func TestMCPMacOSElectronE2E(t *testing.T) {
	runMCPMacOSElectronE2E(t, electronMode{
		name:               "hidden",
		windowAssertion:    "window_mounted",
		windowMessage:      "mounted",
		interactionMessage: "DOM click",
	})
}

// TestMCPMacOSElectronVisibleModeE2E 显式关闭 hidden，守住可见窗口和真实点击语义。
func TestMCPMacOSElectronVisibleModeE2E(t *testing.T) {
	hidden := false
	runMCPMacOSElectronE2E(t, electronMode{
		name:                "visible",
		runnerHidden:        &hidden,
		windowAssertion:     "window_visible",
		windowMessage:       "visible",
		interactionMessage:  "real click",
		expectedRequestJSON: false,
	})
}

// runMCPMacOSElectronE2E 跑一条真实的 Electron 端到端：打包样例 .app -> 通过 MCP
// 触发测试 -> 轮询到终态 -> 读报告，并校验断言、截图、SHA-256 和时间字段。
func runMCPMacOSElectronE2E(t *testing.T, mode electronMode) {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Skip("the MVP macos-electron target requires darwin")
	}

	root := e2ePlatformRoot(t)
	runnerDir := filepath.Join(root, macoselectron.DefaultRunnerDir)
	appPath := sampleAppPath(t)
	artifactZip, artifactSHA := packageApp(t, appPath)

	plugin := macoselectron.New(runnerDir)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	if err := plugin.CheckPrerequisites(ctx); err != nil {
		t.Fatalf("macos-electron prerequisites not met: %v", err)
	}

	dataDir := e2eDataDir(t, mode.name)
	t.Setenv(environmentSentinelName, environmentSentinelValue)
	registry := testtarget.NewRegistry()
	if err := registry.Register(plugin); err != nil {
		t.Fatalf("register plugin: %v", err)
	}
	targets, err := loadTargetsForMode(t, root, registry, mode)
	if err != nil {
		t.Fatalf("load targets: %v", err)
	}
	if len(targets) != 1 || targets[0].ID != targetID {
		t.Fatalf("expected exactly the macos-electron target, got %+v", targets)
	}
	jobs, err := jobstore.New(filepath.Join(dataDir, "jobs"))
	if err != nil {
		t.Fatalf("job store: %v", err)
	}
	if _, err := jobs.InterruptRunning(time.Now().UTC()); err != nil {
		t.Fatalf("interrupt stale jobs: %v", err)
	}
	reports, err := reportstore.New(jobs.Root())
	if err != nil {
		t.Fatalf("report store: %v", err)
	}
	service, err := platform.NewService(
		targets,
		jobs,
		reports,
		artifactinput.New(),
		registry,
		platform.Options{RunTimeout: 4 * time.Minute},
	)
	if err != nil {
		t.Fatalf("new service: %v", err)
	}

	t.Cleanup(func() {
		waitCtx, waitCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer waitCancel()
		_ = service.Wait(waitCtx)
	})

	httpServer := httptest.NewServer(mcpfacade.New(service))
	defer httpServer.Close()

	client := mcp.NewClient(&mcp.Implementation{Name: "e2e-platform-e2e", Version: "1.0.0"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: httpServer.URL + "/mcp"}, nil)
	if err != nil {
		t.Fatalf("connect MCP client: %v", err)
	}
	defer session.Close()

	assertToolCatalog(t, ctx, session)
	assertUnknownTarget(t, ctx, session)
	assertReservedTargetsAreNotRegistered(t, ctx, session)
	assertUnknownJob(t, ctx, session)
	assertChecksumMismatch(t, ctx, session, artifactZip)

	started := callTool[startResult](t, ctx, session, "test.start", map[string]any{
		"target_id":       targetID,
		"artifact_path":   artifactZip,
		"artifact_sha256": artifactSHA,
	})
	if started.JobID == "" || started.State != string(testtarget.StateRunning) {
		t.Fatalf("test.start result = %+v", started)
	}

	// 测试运行中，第二次 start 必须 busy。
	busy := toolError(t, ctx, session, "test.start", map[string]any{
		"target_id":       targetID,
		"artifact_path":   artifactZip,
		"artifact_sha256": artifactSHA,
	})
	requireToolError(t, busy, testtarget.ErrorTestBusy, started.JobID)

	finished := waitForTerminalJob(t, ctx, session, started.JobID)
	if finished.State != string(testtarget.StateSucceeded) {
		t.Fatalf("e2e did not succeed: state=%s stage=%s error=%+v", finished.State, finished.Stage, finished.Error)
	}
	if finished.StartedAt == nil || finished.FinishedAt == nil {
		t.Fatalf("finished job missing timestamps: %+v", finished)
	}

	output := callTool[reportOutput](t, ctx, session, "test.report", map[string]any{
		"job_id": started.JobID,
	})
	verifyReport(t, output, artifactSHA, mode)
	verifyRunnerRequest(t, dataDir, started.JobID, mode)
	assertEnvironmentSentinelNotPersisted(t, dataDir, started.JobID)

	t.Logf("MCP macOS Electron E2E mode=%s job=%s sha256=%s passed=%d failed=%d screenshot=%s report=%s",
		mode.name,
		started.JobID,
		output.Report.Artifact.SHA256,
		output.Report.Summary.Passed,
		output.Report.Summary.Failed,
		output.Report.ScreenshotPath,
		output.ReportPath,
	)
}

func loadTargetsForMode(
	t *testing.T,
	root string,
	registry *testtarget.Registry,
	mode electronMode,
) ([]testtarget.Target, error) {
	t.Helper()
	if mode.runnerHidden == nil {
		// 默认路径必须加载仓库内真实 active target catalog。
		return app.LoadTargets(filepath.Join(root, "configs"), registry)
	}
	configDir := t.TempDir()
	config := fmt.Sprintf(
		`{"id":%q,"plugin":%q,"settings":{"test_timeout_seconds":120,"hidden":%t}}`+"\n",
		targetID,
		targetID,
		*mode.runnerHidden,
	)
	if err := os.WriteFile(
		filepath.Join(configDir, "macos-electron.json"),
		[]byte(config),
		0o600,
	); err != nil {
		t.Fatalf("write %s target config: %v", mode.name, err)
	}
	return app.LoadTargets(configDir, registry)
}

func verifyRunnerRequest(t *testing.T, dataDir, jobID string, mode electronMode) {
	t.Helper()
	path := filepath.Join(dataDir, "jobs", jobID, "runner", "request.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read runner request: %v", err)
	}
	var request map[string]any
	if err := json.Unmarshal(data, &request); err != nil {
		t.Fatalf("decode runner request: %v", err)
	}
	hidden, exists := request["hidden"]
	if mode.expectedRequestJSON == nil {
		if exists {
			t.Fatalf("default hidden runner request must omit hidden, got %v", hidden)
		}
		return
	}
	if !exists || hidden != mode.expectedRequestJSON {
		t.Fatalf(
			"runner request hidden = %v (present=%t), want %v",
			hidden,
			exists,
			mode.expectedRequestJSON,
		)
	}
}

func assertEnvironmentSentinelNotPersisted(t *testing.T, dataDir, jobID string) {
	t.Helper()
	jobDir := filepath.Join(dataDir, "jobs", jobID)
	for _, relativePath := range []string{
		"job.json",
		"report.json",
		"test.log",
		filepath.Join("runner", "request.json"),
		filepath.Join("runner", "result.json"),
	} {
		path := filepath.Join(jobDir, relativePath)
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read sentinel scan target %s: %v", path, err)
		}
		if strings.Contains(string(data), environmentSentinelValue) {
			t.Fatalf("test environment sentinel leaked into %s", path)
		}
	}
}

func verifyReport(t *testing.T, output reportOutput, expectedSHA string, mode electronMode) {
	t.Helper()
	r := output.Report
	if r.State != string(testtarget.StateSucceeded) {
		t.Fatalf("report state = %s", r.State)
	}
	if !strings.EqualFold(r.Artifact.SHA256, expectedSHA) {
		t.Fatalf("report artifact sha256 = %s, want %s", r.Artifact.SHA256, expectedSHA)
	}
	if r.Summary.Passed != 3 || r.Summary.Failed != 0 || r.Summary.Errors != 0 {
		t.Fatalf("unexpected summary: %+v", r.Summary)
	}
	wantAssertions := []string{"heading_clicked", "title_and_text", mode.windowAssertion}
	got := make([]string, 0, len(r.Assertions))
	messages := make(map[string]string, len(r.Assertions))
	for _, a := range r.Assertions {
		if a.Status != "passed" {
			t.Fatalf("assertion %s not passed: %s", a.Name, a.Message)
		}
		got = append(got, a.Name)
		messages[a.Name] = a.Message
	}
	sort.Strings(got)
	if strings.Join(got, ",") != strings.Join(wantAssertions, ",") {
		t.Fatalf("assertions = %v, want %v", got, wantAssertions)
	}
	if !strings.Contains(messages[mode.windowAssertion], mode.windowMessage) {
		t.Fatalf(
			"%s message %q does not contain %q",
			mode.windowAssertion,
			messages[mode.windowAssertion],
			mode.windowMessage,
		)
	}
	if !strings.Contains(messages["heading_clicked"], mode.interactionMessage) {
		t.Fatalf(
			"heading_clicked message %q does not contain %q",
			messages["heading_clicked"],
			mode.interactionMessage,
		)
	}
	if r.FinishedAt == nil || r.DurationMS <= 0 {
		t.Fatalf("report missing duration/finished_at: %+v", r)
	}
	if !filepath.IsAbs(output.ReportPath) || filepath.Base(output.ReportPath) != "report.json" {
		t.Fatalf("unexpected report path: %s", output.ReportPath)
	}
	// 截图必须可解码，且不是只有单一颜色的空白画面。
	if !filepath.IsAbs(r.ScreenshotPath) {
		t.Fatalf("screenshot path is not absolute: %s", r.ScreenshotPath)
	}
	data, err := os.ReadFile(r.ScreenshotPath)
	if err != nil {
		t.Fatalf("read screenshot: %v", err)
	}
	decoded, format, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("screenshot is not a decodable image: %v", err)
	}
	bounds := decoded.Bounds()
	if format != "png" || bounds.Dx() <= 0 || bounds.Dy() <= 0 {
		t.Fatalf("screenshot is not a real PNG with positive dimensions: format=%s %dx%d", format, bounds.Dx(), bounds.Dy())
	}
	if !hasPixelVariation(decoded) {
		t.Fatalf("screenshot contains only one sampled color: %s", r.ScreenshotPath)
	}
}

func hasPixelVariation(decoded image.Image) bool {
	bounds := decoded.Bounds()
	stepX := max(1, bounds.Dx()/32)
	stepY := max(1, bounds.Dy()/32)
	var first color.RGBA
	hasFirst := false
	for y := bounds.Min.Y; y < bounds.Max.Y; y += stepY {
		for x := bounds.Min.X; x < bounds.Max.X; x += stepX {
			pixel := color.RGBAModel.Convert(decoded.At(x, y)).(color.RGBA)
			if !hasFirst {
				first = pixel
				hasFirst = true
				continue
			}
			if pixel != first {
				return true
			}
		}
	}
	return false
}

func assertToolCatalog(t *testing.T, ctx context.Context, session *mcp.ClientSession) {
	t.Helper()
	result, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("tools/list: %v", err)
	}
	if len(result.Tools) != 3 {
		t.Fatalf("tools/list returned %d tools, want exactly 3", len(result.Tools))
	}
	tools := make(map[string]*mcp.Tool, len(result.Tools))
	var names []string
	for _, tool := range result.Tools {
		tools[tool.Name] = tool
		names = append(names, tool.Name)
	}
	sort.Strings(names)
	if got, want := strings.Join(names, ","), "test.report,test.start,test.status"; got != want {
		t.Fatalf("tools/list names = %q, want %q", got, want)
	}
	start := requireAnnotations(t, tools, "test.start")
	if start.ReadOnlyHint || start.IdempotentHint {
		t.Fatalf("test.start annotations = %+v, want non-read-only non-idempotent", start)
	}
	for _, name := range []string{"test.status", "test.report"} {
		a := requireAnnotations(t, tools, name)
		if !a.ReadOnlyHint || !a.IdempotentHint {
			t.Fatalf("%s annotations = %+v, want read-only idempotent", name, a)
		}
	}
}

func requireAnnotations(t *testing.T, tools map[string]*mcp.Tool, name string) *mcp.ToolAnnotations {
	t.Helper()
	tool, ok := tools[name]
	if !ok {
		t.Fatalf("tools/list missing %s", name)
	}
	if tool.Annotations == nil {
		t.Fatalf("%s has no annotations", name)
	}
	return tool.Annotations
}

func assertUnknownTarget(t *testing.T, ctx context.Context, session *mcp.ClientSession) {
	t.Helper()
	message := toolError(t, ctx, session, "test.start", map[string]any{
		"target_id":       "not-configured",
		"artifact_path":   "/tmp/none.zip",
		"artifact_sha256": strings.Repeat("0", 64),
	})
	requireToolError(t, message, testtarget.ErrorInvalidTarget)
}

func assertReservedTargetsAreNotRegistered(t *testing.T, ctx context.Context, session *mcp.ClientSession) {
	t.Helper()
	for _, id := range []string{"ios", "android", "web"} {
		message := toolError(t, ctx, session, "test.start", map[string]any{
			"target_id":       id,
			"artifact_path":   "/tmp/none.zip",
			"artifact_sha256": strings.Repeat("0", 64),
		})
		requireToolError(t, message, testtarget.ErrorInvalidTarget)
	}
}

func assertUnknownJob(t *testing.T, ctx context.Context, session *mcp.ClientSession) {
	t.Helper()
	for _, tool := range []string{"test.status", "test.report"} {
		message := toolError(t, ctx, session, tool, map[string]any{"job_id": "job-does-not-exist"})
		requireToolError(t, message, testtarget.ErrorJobNotFound)
	}
}

func assertChecksumMismatch(t *testing.T, ctx context.Context, session *mcp.ClientSession, artifactZip string) {
	t.Helper()
	message := toolError(t, ctx, session, "test.start", map[string]any{
		"target_id":       targetID,
		"artifact_path":   artifactZip,
		"artifact_sha256": strings.Repeat("a", 64),
	})
	requireToolError(t, message, testtarget.ErrorArtifactChecksumMismatch)
}

func waitForTerminalJob(t *testing.T, ctx context.Context, session *mcp.ClientSession, jobID string) statusResult {
	t.Helper()
	ticker := time.NewTicker(300 * time.Millisecond)
	defer ticker.Stop()
	sawReportNotReady := false
	for {
		status := callTool[statusResult](t, ctx, session, "test.status", map[string]any{"job_id": jobID})
		if status.JobID != jobID {
			t.Fatalf("test.status job_id = %q, want %q", status.JobID, jobID)
		}
		// 运行早期报告未就绪，test.report 应返回 report_not_ready（只检查一次）。
		if !sawReportNotReady && testtarget.State(status.State) == testtarget.StateRunning && status.ReportSummary == nil {
			if message := tryReportError(t, ctx, session, jobID); message != "" {
				requireToolError(t, message, testtarget.ErrorReportNotReady)
				sawReportNotReady = true
			}
		}
		switch testtarget.State(status.State) {
		case testtarget.StateSucceeded, testtarget.StateFailed, testtarget.StateInterrupted:
			return status
		case testtarget.StateRunning:
		default:
			t.Fatalf("unknown state %q", status.State)
		}
		select {
		case <-ctx.Done():
			t.Fatalf("wait for job %s: %v", jobID, ctx.Err())
		case <-ticker.C:
		}
	}
}

// tryReportError 调 test.report，若返回错误则给出错误文本，否则空串（已就绪）。
func tryReportError(t *testing.T, ctx context.Context, session *mcp.ClientSession, jobID string) string {
	t.Helper()
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "test.report", Arguments: map[string]any{"job_id": jobID}})
	if err != nil {
		t.Fatalf("test.report protocol error: %v", err)
	}
	if result.IsError {
		return contentText(result)
	}
	return ""
}

func callTool[T any](t *testing.T, ctx context.Context, session *mcp.ClientSession, name string, args map[string]any) T {
	t.Helper()
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s call failed: %v", name, err)
	}
	if result.IsError {
		t.Fatalf("%s returned unexpected error: %s", name, contentText(result))
	}
	if result.StructuredContent == nil {
		t.Fatalf("%s returned no structured content", name)
	}
	raw, err := json.Marshal(result.StructuredContent)
	if err != nil {
		t.Fatalf("marshal %s result: %v", name, err)
	}
	var output T
	if err := json.Unmarshal(raw, &output); err != nil {
		t.Fatalf("decode %s result: %v\n%s", name, err, raw)
	}
	return output
}

func toolError(t *testing.T, ctx context.Context, session *mcp.ClientSession, name string, args map[string]any) string {
	t.Helper()
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s call failed at protocol level: %v", name, err)
	}
	if !result.IsError {
		t.Fatalf("%s unexpectedly succeeded: %+v", name, result.StructuredContent)
	}
	message := contentText(result)
	if message == "" {
		t.Fatalf("%s returned empty error", name)
	}
	return message
}

func contentText(result *mcp.CallToolResult) string {
	for _, content := range result.Content {
		if text, ok := content.(*mcp.TextContent); ok {
			return text.Text
		}
	}
	return ""
}

func requireToolError(t *testing.T, message, code string, substrings ...string) {
	t.Helper()
	if !strings.Contains(message, code+":") {
		t.Fatalf("tool error %q does not contain stable code %q", message, code)
	}
	for _, substring := range substrings {
		if !strings.Contains(message, substring) {
			t.Fatalf("tool error %q does not contain %q", message, substring)
		}
	}
}

// sampleAppPath 定位 build-service 的样例 .app 产物。
func sampleAppPath(t *testing.T) string {
	t.Helper()
	root := e2ePlatformRoot(t)
	// e2e-platform -> test-platform -> polyforge-kit -> {cd-platform,test-platform}
	candidate := filepath.Clean(filepath.Join(root, "..", "..",
		"cd-platform", "build-service", "fixtures", "sample-electron-app",
		"dist", "mac-arm64", "PolyforgeElectronSample.app"))
	info, err := os.Stat(candidate)
	if err != nil || !info.IsDir() {
		t.Skipf("sample .app not available at %s: %v", candidate, err)
	}
	return candidate
}

// packageApp 用 ditto 把 .app 打成单 app 的 zip，并返回路径与 SHA-256。
func packageApp(t *testing.T, appPath string) (string, string) {
	t.Helper()
	zipPath := filepath.Join(t.TempDir(), "PolyforgeElectronSample-macos.zip")
	command := exec.Command("ditto", "-c", "-k", "--keepParent", appPath, zipPath)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("ditto package .app: %v\n%s", err, output)
	}
	return zipPath, fileSHA256(t, zipPath)
}

func fileSHA256(t *testing.T, path string) string {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	defer file.Close()
	hasher := sha256.New()
	if _, err := io.Copy(hasher, file); err != nil {
		t.Fatalf("hash %s: %v", path, err)
	}
	return hex.EncodeToString(hasher.Sum(nil))
}

// e2eDataDir 默认用临时目录；设 POLYFORGE_KEEP_E2E=1 时用固定目录便于事后检查
// （例如哨兵 secret 泄漏扫描）。
func e2eDataDir(t *testing.T, mode string) string {
	t.Helper()
	if os.Getenv("POLYFORGE_KEEP_E2E") != "1" {
		return t.TempDir()
	}
	dir := filepath.Join("/tmp", "polyforge-e2e-platform-e2e", mode)
	if err := os.RemoveAll(dir); err != nil {
		t.Fatalf("clear persistent E2E directory: %v", err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("create persistent E2E directory: %v", err)
	}
	return dir
}

func e2ePlatformRoot(t *testing.T) string {
	t.Helper()
	_, currentFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("resolve integration test path")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(currentFile), ".."))
}
