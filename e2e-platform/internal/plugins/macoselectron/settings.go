package macoselectron

import (
	"bytes"
	"encoding/json"
	"fmt"
)

const (
	defaultTestTimeoutSeconds = 120
	maxTestTimeoutSeconds     = 600
)

type Settings struct {
	TestTimeoutSeconds int
	Hidden             *bool
	CaptureScreenshot  bool
}

func parseSettings(raw json.RawMessage) (Settings, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return Settings{}, fmt.Errorf("settings must be a JSON object")
	}

	var fields map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &fields); err != nil || fields == nil {
		return Settings{}, fmt.Errorf("settings must be a JSON object")
	}

	var decoded struct {
		TestTimeoutSeconds *int  `json:"test_timeout_seconds"`
		Hidden             *bool `json:"hidden"`
		CaptureScreenshot  *bool `json:"capture_screenshot"`
	}
	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&decoded); err != nil {
		return Settings{}, fmt.Errorf("decode settings: %w", err)
	}

	timeout := defaultTestTimeoutSeconds
	if value, exists := fields["test_timeout_seconds"]; exists {
		if bytes.Equal(bytes.TrimSpace(value), []byte("null")) || decoded.TestTimeoutSeconds == nil {
			return Settings{}, fmt.Errorf("test_timeout_seconds must be a positive integer")
		}
		timeout = *decoded.TestTimeoutSeconds
	}
	if timeout <= 0 || timeout > maxTestTimeoutSeconds {
		return Settings{}, fmt.Errorf(
			"test_timeout_seconds must be between 1 and %d",
			maxTestTimeoutSeconds,
		)
	}
	if value, exists := fields["hidden"]; exists {
		if bytes.Equal(bytes.TrimSpace(value), []byte("null")) || decoded.Hidden == nil {
			return Settings{}, fmt.Errorf("hidden must be a boolean")
		}
	}
	captureScreenshot := false
	if value, exists := fields["capture_screenshot"]; exists {
		if bytes.Equal(bytes.TrimSpace(value), []byte("null")) || decoded.CaptureScreenshot == nil {
			return Settings{}, fmt.Errorf("capture_screenshot must be a boolean")
		}
		captureScreenshot = *decoded.CaptureScreenshot
	}
	return Settings{
		TestTimeoutSeconds: timeout,
		Hidden:             decoded.Hidden,
		CaptureScreenshot:  captureScreenshot,
	}, nil
}
