// Command doc-renderer is the PDF rendering API server.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/team6083/doc-renderer/internal/config"
	"github.com/team6083/doc-renderer/internal/httpx"
	"github.com/team6083/doc-renderer/internal/metrics"
	"github.com/team6083/doc-renderer/internal/ops"
)

// Set at build time with -ldflags "-X main.version=... -X main.commit=...".
var (
	version = "dev"
	commit  = "unknown"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "doc-renderer:", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		return err
	}

	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.LogLevel}))
	slog.SetDefault(logger)
	attrs := append([]slog.Attr{slog.String("version", version), slog.String("commit", commit)}, cfg.Attrs()...)
	logger.LogAttrs(context.Background(), slog.LevelInfo, "starting", attrs...)

	m := metrics.New()
	handler := httpx.Wrap(httpx.NewMux(), httpx.Options{Logger: logger, Metrics: m, Version: version, Commit: commit})

	rc := ops.RunConfig{
		Logger: logger, API: handler, APIAddr: cfg.ListenAddr,
		DrainDelay: ops.DefaultDrainDelay, ShutdownTimeout: cfg.ShutdownTimeout,
	}
	if cfg.MetricsEnabled() {
		rc.Ops = ops.New(m.Registry, logger, version, commit)
		rc.OpsAddr = cfg.MetricsListenAddr
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	return ops.Run(ctx, rc)
}
