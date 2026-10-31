package macoselectron

import (
	"strings"
	"testing"
)

func TestSanitizedEnvironmentStripsCredentials(t *testing.T) {
	input := []string{
		"PATH=/usr/bin",
		"HOME=/Users/tester",
		"GITHUB_TOKEN=secret-token-value",
		"AWS_SECRET_ACCESS_KEY=secret",
		"MY_PASSWORD=hunter2",
		"SIGNING_PRIVATE_KEY=abc",
		"CREDENTIAL_STORE=xyz",
		"LANG=en_US.UTF-8",
		"malformed-no-equals",
	}
	got := sanitizedEnvironment(input)

	joined := strings.Join(got, "\n")
	for _, leaked := range []string{"TOKEN", "SECRET", "PASSWORD", "PRIVATE_KEY", "CREDENTIAL"} {
		if strings.Contains(joined, leaked) {
			t.Errorf("sanitized environment leaked %q: %v", leaked, got)
		}
	}
	// 允许清单内的变量保留。
	if !contains(got, "PATH=/usr/bin") || !contains(got, "HOME=/Users/tester") || !contains(got, "LANG=en_US.UTF-8") {
		t.Errorf("sanitized environment dropped allowed variables: %v", got)
	}
}

func contains(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}
