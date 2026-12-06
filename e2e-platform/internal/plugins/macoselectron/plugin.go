package macoselectron

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/xt-line/polyforge-kit/test-platform/e2e-platform/internal/testtarget"
)

const (
	PluginID              = "macos-electron"
	requiredNodeMajor     = 20
	playwrightCoreVersion = "1.64.1"
	// DefaultRunnerDir 是本地开发布局下 Playwright runner 的默认相对路径。
	// 它是具体 plugin 的知识，由装配点 cmd/e2e-platform/main.go 引用，不进平台核。
	DefaultRunnerDir = "internal/plugins/macoselectron/runner"
)

type Plugin struct {
	runnerDir string
	lookPath  func(string) (string, error)
	run       commandRunner
}

type runnerRequest struct {
	ExecutablePath    string `json:"executable_path"`
	ScreenshotPath    string `json:"screenshot_path,omitempty"`
	WindowTitle       string `json:"window_title"`
	HeadingText       string `json:"heading_text"`
	Hidden            *bool  `json:"hidden,omitempty"`
	CaptureScreenshot bool   `json:"capture_screenshot"`
	LaunchTimeout     int    `json:"launch_timeout_ms"`
	WindowTimeout     int    `json:"window_timeout_ms"`
	ActionTimeout     int    `json:"action_timeout_ms"`
}

type runnerResult struct {
	Assertions     []testtarget.AssertionResult `json:"assertions"`
	ScreenshotPath string                       `json:"screenshot_path"`
	FatalError     string                       `json:"fatal_error,omitempty"`
}

func New(runnerDir string) *Plugin {
	return &Plugin{
		runnerDir: runnerDir,
		lookPath:  exec.LookPath,
		run:       runCommand,
	}
}

func (p *Plugin) ID() string {
	return PluginID
}

func (p *Plugin) Validate(raw json.RawMessage) error {
	_, err := parseSettings(raw)
	return err
}

func (p *Plugin) CheckPrerequisites(ctx context.Context) error {
	if runtime.GOOS != "darwin" {
		return prerequisiteError("macos-electron plugin requires macOS", nil)
	}
	for _, executable := range []string{"node", "ditto", "plutil"} {
		if _, err := p.lookPath(executable); err != nil {
			return prerequisiteError(executable+" executable is not available", err)
		}
	}
	if err := p.checkNodeVersion(ctx); err != nil {
		return err
	}
	return p.checkRunnerInstallation()
}

func (p *Plugin) Run(ctx context.Context, req testtarget.Request) (testtarget.Result, error) {
	settings, err := parseSettings(req.Settings)
	if err != nil {
		return testtarget.Result{}, invalid(err.Error())
	}
	if strings.TrimSpace(req.Workspace) == "" {
		return testtarget.Result{}, invalid("workspace is required")
	}
	if req.Log == nil {
		req.Log = io.Discard
	}

	workspace, err := filepath.Abs(req.Workspace)
	if err != nil {
		return testtarget.Result{}, invalid("workspace path is invalid")
	}
	artifactPath, err := filepath.Abs(req.Artifact.Path)
	if err != nil || !within(workspace, artifactPath) {
		return testtarget.Result{}, invalid("staged artifact is outside the job workspace")
	}
	artifactInfo, err := os.Lstat(artifactPath)
	if err != nil || !artifactInfo.Mode().IsRegular() || artifactInfo.Mode()&os.ModeSymlink != 0 {
		return testtarget.Result{}, invalid("staged artifact is not a regular file")
	}
	if err := validateArtifactArchive(artifactPath); err != nil {
		return testtarget.Result{}, &testtarget.TestError{
			Code:    testtarget.ErrorArtifactUnavailable,
			Message: "artifact zip failed security validation",
			Cause:   err,
		}
	}

	if err := p.checkRunnerInstallation(); err != nil {
		return testtarget.Result{}, err
	}
	timeout := time.Duration(settings.TestTimeoutSeconds) * time.Second
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	environment := sanitizedEnvironment(req.Env)

	extractDir := filepath.Join(workspace, "extracted")
	if err := os.RemoveAll(extractDir); err != nil {
		return testtarget.Result{}, testFailure("could not clean the extraction directory", err)
	}
	if err := os.MkdirAll(extractDir, 0o700); err != nil {
		return testtarget.Result{}, testFailure("could not create the extraction directory", err)
	}
	defer os.RemoveAll(extractDir)

	fmt.Fprintf(req.Log, "$ ditto -x -k %s %s\n", artifactPath, extractDir)
	if err := p.run(runCtx, "ditto", []string{"-x", "-k", artifactPath, extractDir}, "", environment, req.Log, req.Log); err != nil {
		if runCtx.Err() != nil {
			return testtarget.Result{}, timeoutOrCanceled(runCtx.Err())
		}
		return testtarget.Result{}, testFailure("ditto could not extract the artifact", err)
	}

	appPath, err := findSingleAppBundle(extractDir)
	if err != nil {
		return testtarget.Result{}, testFailure("artifact does not contain one usable .app bundle", err)
	}
	executablePath, err := p.findExecutable(runCtx, workspace, appPath, environment, req.Log)
	if err != nil {
		return testtarget.Result{}, err
	}

	runnerOutputDir := filepath.Join(workspace, "runner")
	if err := os.MkdirAll(runnerOutputDir, 0o700); err != nil {
		return testtarget.Result{}, testFailure("could not create the runner directory", err)
	}
	requestPath := filepath.Join(runnerOutputDir, "request.json")
	resultPath := filepath.Join(runnerOutputDir, "result.json")
	screenshotPath := ""
	_ = os.Remove(resultPath)
	if settings.CaptureScreenshot {
		screenshotPath = filepath.Join(workspace, "screenshot.png")
		_ = os.Remove(screenshotPath)
	}

	timeoutMS := int(timeout.Milliseconds())
	auxiliaryTimeoutMS := min(30_000, max(1_000, timeoutMS/4))
	request := runnerRequest{
		ExecutablePath:    executablePath,
		ScreenshotPath:    screenshotPath,
		WindowTitle:       "Polyforge Electron Sample",
		HeadingText:       "Polyforge build-service",
		Hidden:            settings.Hidden,
		CaptureScreenshot: settings.CaptureScreenshot,
		LaunchTimeout:     auxiliaryTimeoutMS,
		WindowTimeout:     auxiliaryTimeoutMS,
		ActionTimeout:     min(10_000, auxiliaryTimeoutMS),
	}
	if err := writeJSONAtomically(requestPath, request); err != nil {
		return testtarget.Result{}, testFailure("could not write the runner request", err)
	}

	runnerPath := filepath.Join(p.runnerDir, "runner.mjs")
	fmt.Fprintf(req.Log, "$ node %s %s %s\n", runnerPath, requestPath, resultPath)
	commandErr := p.run(
		runCtx,
		"node",
		[]string{runnerPath, requestPath, resultPath},
		p.runnerDir,
		environment,
		req.Log,
		req.Log,
	)

	result, resultErr := readRunnerResult(resultPath)
	if resultErr != nil {
		if runCtx.Err() != nil {
			return testtarget.Result{}, timeoutOrCanceled(runCtx.Err())
		}
		if commandErr != nil {
			return testtarget.Result{}, testFailure("Playwright runner exited without a usable result", commandErr)
		}
		return testtarget.Result{}, testFailure("Playwright runner returned an invalid result", resultErr)
	}
	partial := testtarget.Result{
		Assertions: result.Assertions,
	}
	if settings.CaptureScreenshot {
		partial.ScreenshotPath = result.ScreenshotPath
	} else if strings.TrimSpace(result.ScreenshotPath) != "" {
		return partial, testFailure("Playwright runner returned an unexpected screenshot", nil)
	}
	if result.FatalError != "" {
		return partial, testFailure(result.FatalError, nil)
	}
	if commandErr != nil {
		if runCtx.Err() != nil {
			return partial, timeoutOrCanceled(runCtx.Err())
		}
		return partial, testFailure("Playwright runner failed", commandErr)
	}
	if len(result.Assertions) == 0 {
		return partial, testFailure("Playwright runner produced no assertions", nil)
	}
	if settings.CaptureScreenshot {
		if err := validateScreenshot(workspace, result.ScreenshotPath); err != nil {
			return partial, err
		}
	}
	return partial, nil
}

func (p *Plugin) checkNodeVersion(ctx context.Context) error {
	var output bytes.Buffer
	checkCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := p.run(checkCtx, "node", []string{"--version"}, "", sanitizedEnvironment(os.Environ()), &output, &output); err != nil {
		return prerequisiteError("could not determine the Node.js version", err)
	}
	version := strings.TrimSpace(output.String())
	if !strings.HasPrefix(version, "v") {
		return prerequisiteError("Node.js returned an invalid version", nil)
	}
	majorText, _, _ := strings.Cut(strings.TrimPrefix(version, "v"), ".")
	major, err := strconv.Atoi(majorText)
	if err != nil || major < requiredNodeMajor {
		return prerequisiteError(fmt.Sprintf("Node.js v%d or newer is required", requiredNodeMajor), err)
	}
	return nil
}

func (p *Plugin) checkRunnerInstallation() error {
	absolute, err := filepath.Abs(p.runnerDir)
	if err != nil {
		return prerequisiteError("runner directory is invalid", err)
	}
	p.runnerDir = absolute
	runnerPath := filepath.Join(absolute, "runner.mjs")
	if info, err := os.Stat(runnerPath); err != nil || !info.Mode().IsRegular() {
		return prerequisiteError("Playwright runner.mjs is not available", err)
	}

	packagePath := filepath.Join(absolute, "node_modules", "playwright-core", "package.json")
	data, err := os.ReadFile(packagePath)
	if err != nil {
		return prerequisiteError("playwright-core is not installed in the runner directory", err)
	}
	var metadata struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(data, &metadata); err != nil {
		return prerequisiteError("playwright-core package metadata is invalid", err)
	}
	if metadata.Version != playwrightCoreVersion {
		return prerequisiteError(
			fmt.Sprintf("playwright-core version must be exactly %s", playwrightCoreVersion),
			nil,
		)
	}
	return nil
}

func (p *Plugin) findExecutable(
	ctx context.Context,
	workspace string,
	appPath string,
	environment []string,
	log io.Writer,
) (string, error) {
	plistPath := filepath.Join(appPath, "Contents", "Info.plist")
	info, err := os.Lstat(plistPath)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return "", testFailure("app bundle is missing a regular Contents/Info.plist", err)
	}

	var output bytes.Buffer
	if err := p.run(
		ctx,
		"plutil",
		[]string{"-extract", "CFBundleExecutable", "raw", "-o", "-", plistPath},
		"",
		environment,
		&output,
		&output,
	); err != nil {
		return "", testFailure("app bundle has no readable CFBundleExecutable", err)
	}
	executableName := strings.TrimSpace(output.String())
	if executableName == "" || filepath.Base(executableName) != executableName || strings.ContainsAny(executableName, `/\`) {
		return "", testFailure("CFBundleExecutable is not a single file name", nil)
	}

	executablePath := filepath.Join(appPath, "Contents", "MacOS", executableName)
	executableInfo, err := os.Lstat(executablePath)
	if err != nil ||
		!executableInfo.Mode().IsRegular() ||
		executableInfo.Mode()&os.ModeSymlink != 0 ||
		executableInfo.Mode().Perm()&0o111 == 0 ||
		!within(workspace, executablePath) {
		return "", testFailure("CFBundleExecutable is not an executable regular file inside the workspace", err)
	}
	fmt.Fprintf(log, "app bundle executable=%s\n", executablePath)
	return executablePath, nil
}

func readRunnerResult(path string) (runnerResult, error) {
	file, err := os.Open(path)
	if err != nil {
		return runnerResult{}, err
	}
	defer file.Close()

	decoder := json.NewDecoder(io.LimitReader(file, 4<<20))
	decoder.DisallowUnknownFields()
	var result runnerResult
	if err := decoder.Decode(&result); err != nil {
		return runnerResult{}, err
	}
	for _, assertion := range result.Assertions {
		if strings.TrimSpace(assertion.Name) == "" {
			return runnerResult{}, fmt.Errorf("assertion name is empty")
		}
		if assertion.Status != "passed" && assertion.Status != "failed" {
			return runnerResult{}, fmt.Errorf("assertion %q has invalid status", assertion.Name)
		}
		if assertion.DurationMS < 0 {
			return runnerResult{}, fmt.Errorf("assertion %q has invalid duration", assertion.Name)
		}
	}
	return result, nil
}

func validateScreenshot(workspace, screenshotPath string) error {
	if strings.TrimSpace(screenshotPath) == "" {
		return testFailure("Playwright runner did not produce a screenshot", nil)
	}
	absolute, err := filepath.Abs(screenshotPath)
	if err != nil || !within(workspace, absolute) {
		return testFailure("Playwright screenshot is outside the job workspace", err)
	}
	info, err := os.Lstat(absolute)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Size() == 0 {
		return testFailure("Playwright screenshot is not a valid regular file", err)
	}
	return nil
}

func writeJSONAtomically(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	temp, err := os.CreateTemp(filepath.Dir(path), ".request-*.tmp")
	if err != nil {
		return err
	}
	tempPath := temp.Name()
	defer os.Remove(tempPath)
	if err := temp.Chmod(0o600); err != nil {
		temp.Close()
		return err
	}
	if _, err := temp.Write(data); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Sync(); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return os.Rename(tempPath, path)
}

func within(root, candidate string) bool {
	relative, err := filepath.Rel(root, candidate)
	if err != nil {
		return false
	}
	return relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}

func timeoutOrCanceled(err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return &testtarget.TestError{
			Code:    testtarget.ErrorTestFailed,
			Message: "macOS Electron test timed out",
			Cause:   err,
		}
	}
	return &testtarget.TestError{
		Code:    testtarget.ErrorTestFailed,
		Message: "macOS Electron test was canceled",
		Cause:   err,
	}
}

func prerequisiteError(message string, cause error) error {
	return &testtarget.TestError{
		Code:    testtarget.ErrorPrerequisiteMissing,
		Message: message,
		Cause:   cause,
	}
}

func testFailure(message string, cause error) error {
	return &testtarget.TestError{
		Code:    testtarget.ErrorTestFailed,
		Message: message,
		Cause:   cause,
	}
}

func invalid(message string) error {
	return &testtarget.TestError{
		Code:    testtarget.ErrorInvalidArgument,
		Message: message,
	}
}
