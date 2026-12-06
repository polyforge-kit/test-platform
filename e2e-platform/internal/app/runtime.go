package app

import (
	"fmt"
	"net"
	"os"
	"strings"
)

// RuntimeConfig 只承载所有测试目标共用的运行时参数。它不含任何具体 plugin
// 的路径或框架知识——具体 runner 目录由唯一的装配点 cmd/e2e-platform/main.go
// 通过 PluginRunnerDir 决定，平台核对此零知识（Property 1）。
type RuntimeConfig struct {
	MCPAddr   string
	DataDir   string
	ConfigDir string
	// PluginRunnerDir 是 E2E_PLATFORM_RUNNER_DIR 的原始值，未设置时为空。
	// 平台核不给它兜默认值，默认值归装配点所有。
	PluginRunnerDir string
}

func LoadRuntimeConfig() (RuntimeConfig, error) {
	config := RuntimeConfig{
		MCPAddr:         envOrDefault("E2E_PLATFORM_ADDR", "127.0.0.1:8920"),
		DataDir:         envOrDefault("E2E_PLATFORM_DATA_DIR", ".e2e-platform-data"),
		ConfigDir:       envOrDefault("E2E_PLATFORM_CONFIG_DIR", "configs"),
		PluginRunnerDir: os.Getenv("E2E_PLATFORM_RUNNER_DIR"),
	}
	if err := ValidateLoopbackAddr(config.MCPAddr); err != nil {
		return RuntimeConfig{}, err
	}
	for name, value := range map[string]string{
		"E2E_PLATFORM_DATA_DIR":   config.DataDir,
		"E2E_PLATFORM_CONFIG_DIR": config.ConfigDir,
	} {
		if strings.TrimSpace(value) == "" {
			return RuntimeConfig{}, fmt.Errorf("%s must not be empty", name)
		}
	}
	return config, nil
}

func ValidateLoopbackAddr(addr string) error {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("E2E_PLATFORM_ADDR must be a host:port address: %w", err)
	}
	if port == "" {
		return fmt.Errorf("E2E_PLATFORM_ADDR must include a port")
	}
	if host == "localhost" {
		return nil
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return fmt.Errorf("E2E_PLATFORM_ADDR must bind to a loopback address")
	}
	return nil
}

func envOrDefault(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}
