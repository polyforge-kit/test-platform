package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/xt-line/polyforge-kit/test-platform/e2e-platform/internal/app"
	"github.com/xt-line/polyforge-kit/test-platform/e2e-platform/internal/artifactinput"
	"github.com/xt-line/polyforge-kit/test-platform/e2e-platform/internal/jobstore"
	"github.com/xt-line/polyforge-kit/test-platform/e2e-platform/internal/mcpfacade"
	"github.com/xt-line/polyforge-kit/test-platform/e2e-platform/internal/platform"
	"github.com/xt-line/polyforge-kit/test-platform/e2e-platform/internal/plugins/macoselectron"
	"github.com/xt-line/polyforge-kit/test-platform/e2e-platform/internal/reportstore"
	"github.com/xt-line/polyforge-kit/test-platform/e2e-platform/internal/testtarget"
)

func main() {
	if err := run(); err != nil {
		log.Printf("e2e-platform: %v", err)
		os.Exit(1)
	}
}

func run() error {
	runtimeConfig, err := app.LoadRuntimeConfig()
	if err != nil {
		return err
	}

	// runner 目录的默认值归装配点所有：平台核对具体 plugin 的路径零知识。
	runnerDir := runtimeConfig.PluginRunnerDir
	if runnerDir == "" {
		runnerDir = macoselectron.DefaultRunnerDir
	}

	registry := testtarget.NewRegistry()
	if err := registry.Register(macoselectron.New(runnerDir)); err != nil {
		return err
	}
	targets, err := app.LoadTargets(runtimeConfig.ConfigDir, registry)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for _, plugin := range registry.All() {
		checker, ok := plugin.(testtarget.PrerequisiteChecker)
		if !ok {
			continue
		}
		if err := checker.CheckPrerequisites(ctx); err != nil {
			return err
		}
	}

	jobs, err := jobstore.New(filepath.Join(runtimeConfig.DataDir, "jobs"))
	if err != nil {
		return err
	}
	interrupted, err := jobs.InterruptRunning(time.Now().UTC())
	if err != nil {
		return err
	}
	for _, jobID := range interrupted {
		log.Printf("marked unfinished job %s as interrupted", jobID)
	}
	reports, err := reportstore.New(jobs.Root())
	if err != nil {
		return err
	}
	service, err := platform.NewService(
		targets,
		jobs,
		reports,
		artifactinput.New(),
		registry,
		platform.Options{},
	)
	if err != nil {
		return err
	}

	server := &http.Server{
		Addr:              runtimeConfig.MCPAddr,
		Handler:           mcpfacade.New(service),
		ReadHeaderTimeout: 10 * time.Second,
	}
	serverErrors := make(chan error, 1)
	go func() {
		log.Printf("MCP listening on http://%s/mcp", runtimeConfig.MCPAddr)
		serverErrors <- server.ListenAndServe()
	}()

	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(signals)

	select {
	case err := <-serverErrors:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case received := <-signals:
		log.Printf("received %s, shutting down", received)
	}

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer shutdownCancel()
	return server.Shutdown(shutdownCtx)
}
