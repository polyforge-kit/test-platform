package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/xt-line/polyforge-kit/test-platform/e2e-platform/internal/testtarget"
)

// fakePlugin 只认识特定 id，并对 settings 做最小校验。
type fakePlugin struct {
	id       string
	validate func(json.RawMessage) error
}

func (p fakePlugin) ID() string { return p.id }
func (p fakePlugin) Validate(raw json.RawMessage) error {
	if p.validate != nil {
		return p.validate(raw)
	}
	return nil
}
func (p fakePlugin) Run(context.Context, testtarget.Request) (testtarget.Result, error) {
	return testtarget.Result{}, nil
}

type fakeResolver map[string]testtarget.Plugin

func (r fakeResolver) Resolve(id string) (testtarget.Plugin, error) {
	if plugin, ok := r[id]; ok {
		return plugin, nil
	}
	return nil, testtarget.ErrPluginNotFound
}

func writeConfig(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
		t.Fatalf("write config %s: %v", name, err)
	}
}

func resolver() fakeResolver {
	return fakeResolver{"macos-electron": fakePlugin{id: "macos-electron"}}
}

func TestLoadTargetsHappyPath(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, "macos-electron.json", `{"id":"macos-electron","plugin":"macos-electron","settings":{"test_timeout_seconds":120}}`)
	targets, err := LoadTargets(dir, resolver())
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if len(targets) != 1 || targets[0].ID != "macos-electron" {
		t.Fatalf("unexpected targets: %+v", targets)
	}
}

func TestLoadTargetsIgnoresNonJSON(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, "macos-electron.json", `{"id":"macos-electron","plugin":"macos-electron","settings":{}}`)
	// 占位示例以 .json.example 结尾，不应被加载。
	writeConfig(t, dir, "ios.json.example", `{"id":"ios","plugin":"ios","settings":{}}`)
	targets, err := LoadTargets(dir, resolver())
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if len(targets) != 1 {
		t.Fatalf("expected only the .json target, got %d", len(targets))
	}
}

func TestLoadTargetsRejectsUnknownField(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, "macos-electron.json", `{"id":"macos-electron","plugin":"macos-electron","settings":{},"extra":true}`)
	if _, err := LoadTargets(dir, resolver()); err == nil {
		t.Fatal("expected unknown field to be rejected")
	}
}

func TestLoadTargetsRejectsEmptyID(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, "bad.json", `{"id":"","plugin":"macos-electron","settings":{}}`)
	if _, err := LoadTargets(dir, resolver()); err == nil {
		t.Fatal("expected empty id to be rejected")
	}
}

func TestLoadTargetsRejectsDuplicateID(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, "a.json", `{"id":"macos-electron","plugin":"macos-electron","settings":{}}`)
	writeConfig(t, dir, "b.json", `{"id":"macos-electron","plugin":"macos-electron","settings":{}}`)
	if _, err := LoadTargets(dir, resolver()); err == nil {
		t.Fatal("expected duplicate id to be rejected")
	}
}

func TestLoadTargetsRejectsUnresolvablePlugin(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, "web.json", `{"id":"web","plugin":"web","settings":{}}`)
	if _, err := LoadTargets(dir, resolver()); err == nil {
		t.Fatal("expected unresolvable plugin to be rejected")
	}
}

func TestLoadTargetsPropagatesSettingsValidation(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, "macos-electron.json", `{"id":"macos-electron","plugin":"macos-electron","settings":{"test_timeout_seconds":-1}}`)
	res := fakeResolver{"macos-electron": fakePlugin{
		id: "macos-electron",
		validate: func(raw json.RawMessage) error {
			return errors.New("bad settings")
		},
	}}
	if _, err := LoadTargets(dir, res); err == nil {
		t.Fatal("expected plugin settings validation error to propagate")
	}
}

func TestLoadTargetsEmptyDir(t *testing.T) {
	if _, err := LoadTargets(t.TempDir(), resolver()); err == nil {
		t.Fatal("expected empty config dir to be rejected")
	}
}
