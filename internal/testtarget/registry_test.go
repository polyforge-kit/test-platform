package testtarget

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

type stubPlugin struct {
	id string
}

func (p stubPlugin) ID() string                            { return p.id }
func (p stubPlugin) Validate(json.RawMessage) error        { return nil }
func (p stubPlugin) Run(context.Context, Request) (Result, error) {
	return Result{}, nil
}

func TestRegistryRegisterAndResolve(t *testing.T) {
	registry := NewRegistry()
	if err := registry.Register(stubPlugin{id: "macos-electron"}); err != nil {
		t.Fatalf("register: %v", err)
	}
	plugin, err := registry.Resolve("macos-electron")
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if plugin.ID() != "macos-electron" {
		t.Fatalf("resolved wrong plugin: %s", plugin.ID())
	}
}

func TestRegistryRejectsNilAndEmptyID(t *testing.T) {
	registry := NewRegistry()
	if err := registry.Register(nil); err == nil {
		t.Fatal("expected nil plugin to be rejected")
	}
	if err := registry.Register(stubPlugin{id: "  "}); err == nil {
		t.Fatal("expected empty id to be rejected")
	}
}

func TestRegistryRejectsDuplicateWithoutOverwrite(t *testing.T) {
	registry := NewRegistry()
	original := stubPlugin{id: "macos-electron"}
	if err := registry.Register(original); err != nil {
		t.Fatalf("register: %v", err)
	}
	if err := registry.Register(stubPlugin{id: "macos-electron"}); err == nil {
		t.Fatal("expected duplicate id to be rejected")
	}
	// 原注册表不被覆盖。
	plugin, err := registry.Resolve("macos-electron")
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if plugin != Plugin(original) {
		t.Fatal("duplicate registration overwrote the original plugin")
	}
}

func TestRegistryResolveUnknownIsNotFound(t *testing.T) {
	registry := NewRegistry()
	_, err := registry.Resolve("ios")
	if !errors.Is(err, ErrPluginNotFound) {
		t.Fatalf("expected ErrPluginNotFound, got %v", err)
	}
}
