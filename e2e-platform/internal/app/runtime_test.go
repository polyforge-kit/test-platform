package app

import "testing"

func TestValidateLoopbackAddr(t *testing.T) {
	valid := []string{"127.0.0.1:8920", "localhost:8920", "[::1]:8920"}
	for _, addr := range valid {
		if err := ValidateLoopbackAddr(addr); err != nil {
			t.Errorf("expected %q to be valid, got %v", addr, err)
		}
	}
	invalid := []string{"0.0.0.0:8920", "192.168.1.5:8920", "example.com:8920", "127.0.0.1", ""}
	for _, addr := range invalid {
		if err := ValidateLoopbackAddr(addr); err == nil {
			t.Errorf("expected %q to be rejected", addr)
		}
	}
}
