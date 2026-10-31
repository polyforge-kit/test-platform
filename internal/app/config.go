package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"

	"github.com/xt-line/polyforge-kit/test-platform/e2e-platform/internal/testtarget"
)

var targetIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

func LoadTargets(dir string, resolver testtarget.PluginResolver) ([]testtarget.Target, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("read target config directory %q: %w", dir, err)
	}

	var files []string
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		files = append(files, entry.Name())
	}
	sort.Strings(files)
	if len(files) == 0 {
		return nil, fmt.Errorf("target config directory %q contains no JSON files", dir)
	}

	targets := make([]testtarget.Target, 0, len(files))
	seen := make(map[string]string, len(files))
	for _, name := range files {
		target, err := loadTarget(filepath.Join(dir, name))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		if previous, exists := seen[target.ID]; exists {
			return nil, fmt.Errorf("%s: target id %q duplicates %s", name, target.ID, previous)
		}
		plugin, err := resolver.Resolve(target.Plugin)
		if err != nil {
			return nil, fmt.Errorf("%s: plugin %q is not registered", name, target.Plugin)
		}
		if err := plugin.Validate(target.Settings); err != nil {
			return nil, fmt.Errorf("%s: plugin settings: %w", name, err)
		}
		seen[target.ID] = name
		targets = append(targets, target)
	}
	return targets, nil
}

func loadTarget(path string) (testtarget.Target, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return testtarget.Target{}, fmt.Errorf("read target: %w", err)
	}

	var target testtarget.Target
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&target); err != nil {
		return testtarget.Target{}, fmt.Errorf("decode target: %w", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err == nil {
			return testtarget.Target{}, fmt.Errorf("decode target: multiple JSON values")
		}
		return testtarget.Target{}, fmt.Errorf("decode trailing data: %w", err)
	}
	if err := validateTarget(target); err != nil {
		return testtarget.Target{}, err
	}
	return target, nil
}

func validateTarget(target testtarget.Target) error {
	if !targetIDPattern.MatchString(target.ID) {
		return fmt.Errorf("id must be a non-empty stable identifier")
	}
	if !targetIDPattern.MatchString(target.Plugin) {
		return fmt.Errorf("plugin must be a non-empty stable identifier")
	}
	if len(target.Settings) == 0 || !json.Valid(target.Settings) {
		return fmt.Errorf("settings must be a valid JSON object")
	}
	var settings map[string]json.RawMessage
	if err := json.Unmarshal(target.Settings, &settings); err != nil || settings == nil {
		return fmt.Errorf("settings must be a valid JSON object")
	}
	return nil
}

func TargetCatalog(targets []testtarget.Target) map[string]testtarget.Target {
	catalog := make(map[string]testtarget.Target, len(targets))
	for _, target := range targets {
		catalog[target.ID] = target
	}
	return catalog
}
