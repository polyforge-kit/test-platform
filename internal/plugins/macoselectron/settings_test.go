package macoselectron

import (
	"encoding/json"
	"testing"
)

func TestParseSettingsDefault(t *testing.T) {
	settings, err := parseSettings(json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if settings.TestTimeoutSeconds != defaultTestTimeoutSeconds {
		t.Fatalf("expected default %d, got %d", defaultTestTimeoutSeconds, settings.TestTimeoutSeconds)
	}
}

func TestParseSettingsExplicit(t *testing.T) {
	settings, err := parseSettings(json.RawMessage(`{"test_timeout_seconds":300}`))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if settings.TestTimeoutSeconds != 300 {
		t.Fatalf("expected 300, got %d", settings.TestTimeoutSeconds)
	}
}

func TestParseSettingsRejectsInvalid(t *testing.T) {
	cases := []string{
		``,
		`null`,
		`[]`,
		`{"test_timeout_seconds":0}`,
		`{"test_timeout_seconds":-5}`,
		`{"test_timeout_seconds":601}`,
		`{"test_timeout_seconds":null}`,
		`{"test_timeout_seconds":"120"}`,
		`{"unknown":true}`,
	}
	for _, raw := range cases {
		if _, err := parseSettings(json.RawMessage(raw)); err == nil {
			t.Errorf("expected %q to be rejected", raw)
		}
	}
}

func TestValidateDelegatesToParse(t *testing.T) {
	plugin := New("runner")
	if err := plugin.Validate(json.RawMessage(`{"test_timeout_seconds":120}`)); err != nil {
		t.Fatalf("validate valid settings: %v", err)
	}
	if err := plugin.Validate(json.RawMessage(`{"test_timeout_seconds":0}`)); err == nil {
		t.Fatal("expected invalid settings to fail validation")
	}
}
