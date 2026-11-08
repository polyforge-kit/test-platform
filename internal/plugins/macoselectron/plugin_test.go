package macoselectron

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/xt-line/polyforge-kit/test-platform/e2e-platform/internal/testtarget"
)

func TestRunnerRequestScreenshotIsExplicitAndOptional(t *testing.T) {
	data, err := json.Marshal(runnerRequest{CaptureScreenshot: false})
	if err != nil {
		t.Fatalf("marshal disabled request: %v", err)
	}
	var disabled map[string]any
	if err := json.Unmarshal(data, &disabled); err != nil {
		t.Fatalf("decode disabled request: %v", err)
	}
	if disabled["capture_screenshot"] != false {
		t.Fatalf("capture_screenshot = %v, want false", disabled["capture_screenshot"])
	}
	if _, exists := disabled["screenshot_path"]; exists {
		t.Fatalf("disabled request contains screenshot_path: %s", data)
	}

	data, err = json.Marshal(runnerRequest{CaptureScreenshot: true, ScreenshotPath: "/tmp/shot.png"})
	if err != nil {
		t.Fatalf("marshal enabled request: %v", err)
	}
	var enabled map[string]any
	if err := json.Unmarshal(data, &enabled); err != nil {
		t.Fatalf("decode enabled request: %v", err)
	}
	if enabled["capture_screenshot"] != true || enabled["screenshot_path"] != "/tmp/shot.png" {
		t.Fatalf("enabled request = %s", data)
	}
}

func codeOf(t *testing.T, err error) string {
	t.Helper()
	var coded testtarget.CodedError
	if !errors.As(err, &coded) {
		t.Fatalf("error is not coded: %v", err)
	}
	return coded.ErrorCode()
}

// installedRunner 造一个满足 checkRunnerInstallation 的最小 runner 目录。
func installedRunner(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "runner.mjs"), []byte("// runner"), 0o600); err != nil {
		t.Fatalf("write runner.mjs: %v", err)
	}
	pkgDir := filepath.Join(dir, "node_modules", "playwright-core")
	if err := os.MkdirAll(pkgDir, 0o700); err != nil {
		t.Fatalf("mkdir pw-core: %v", err)
	}
	if err := os.WriteFile(filepath.Join(pkgDir, "package.json"), []byte(`{"version":"`+playwrightCoreVersion+`"}`), 0o600); err != nil {
		t.Fatalf("write pw-core pkg: %v", err)
	}
	return dir
}

func TestCheckPrerequisitesMissingExecutable(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("prerequisite check is darwin-specific")
	}
	plugin := New(installedRunner(t))
	plugin.lookPath = func(name string) (string, error) {
		if name == "ditto" {
			return "", errors.New("not found")
		}
		return "/usr/bin/" + name, nil
	}
	err := plugin.CheckPrerequisites(context.Background())
	if err == nil || codeOf(t, err) != testtarget.ErrorPrerequisiteMissing {
		t.Fatalf("expected prerequisite_missing for missing ditto, got %v", err)
	}
}

func TestCheckPrerequisitesOldNode(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("prerequisite check is darwin-specific")
	}
	plugin := New(installedRunner(t))
	plugin.lookPath = func(name string) (string, error) { return "/usr/bin/" + name, nil }
	plugin.run = func(_ context.Context, name string, _ []string, _ string, _ []string, stdout, _ io.Writer) error {
		if name == "node" {
			io.WriteString(stdout, "v18.0.0\n")
		}
		return nil
	}
	err := plugin.CheckPrerequisites(context.Background())
	if err == nil || codeOf(t, err) != testtarget.ErrorPrerequisiteMissing {
		t.Fatalf("expected prerequisite_missing for old node, got %v", err)
	}
}

func TestCheckPrerequisitesWrongPlaywrightVersion(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("prerequisite check is darwin-specific")
	}
	dir := installedRunner(t)
	// 覆盖成错误版本。
	pkgPath := filepath.Join(dir, "node_modules", "playwright-core", "package.json")
	if err := os.WriteFile(pkgPath, []byte(`{"version":"1.0.0"}`), 0o600); err != nil {
		t.Fatalf("overwrite pkg: %v", err)
	}
	plugin := New(dir)
	plugin.lookPath = func(name string) (string, error) { return "/usr/bin/" + name, nil }
	plugin.run = func(_ context.Context, name string, _ []string, _ string, _ []string, stdout, _ io.Writer) error {
		if name == "node" {
			io.WriteString(stdout, "v24.0.0\n")
		}
		return nil
	}
	err := plugin.CheckPrerequisites(context.Background())
	if err == nil || codeOf(t, err) != testtarget.ErrorPrerequisiteMissing {
		t.Fatalf("expected prerequisite_missing for wrong pw-core version, got %v", err)
	}
}

func TestCheckPrerequisitesMissingRunner(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("prerequisite check is darwin-specific")
	}
	plugin := New(t.TempDir()) // 空目录，没有 runner.mjs
	plugin.lookPath = func(name string) (string, error) { return "/usr/bin/" + name, nil }
	plugin.run = func(_ context.Context, name string, _ []string, _ string, _ []string, stdout, _ io.Writer) error {
		if name == "node" {
			io.WriteString(stdout, "v24.0.0\n")
		}
		return nil
	}
	err := plugin.CheckPrerequisites(context.Background())
	if err == nil || codeOf(t, err) != testtarget.ErrorPrerequisiteMissing {
		t.Fatalf("expected prerequisite_missing for missing runner, got %v", err)
	}
}

func TestCheckPrerequisitesHappyPath(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("prerequisite check is darwin-specific")
	}
	plugin := New(installedRunner(t))
	plugin.lookPath = func(name string) (string, error) { return "/usr/bin/" + name, nil }
	plugin.run = func(_ context.Context, name string, _ []string, _ string, _ []string, stdout, _ io.Writer) error {
		if name == "node" {
			io.WriteString(stdout, "v24.19.0\n")
		}
		return nil
	}
	if err := plugin.CheckPrerequisites(context.Background()); err != nil {
		t.Fatalf("expected prerequisites to pass, got %v", err)
	}
}
