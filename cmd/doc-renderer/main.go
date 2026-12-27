// Command doc-renderer is the PDF rendering API server.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/team6083/doc-renderer/internal/api"
	"github.com/team6083/doc-renderer/internal/auth"
	"github.com/team6083/doc-renderer/internal/config"
	"github.com/team6083/doc-renderer/internal/glyphs"
	"github.com/team6083/doc-renderer/internal/metrics"
	"github.com/team6083/doc-renderer/internal/ops"
	"github.com/team6083/doc-renderer/internal/render"
	"github.com/team6083/doc-renderer/internal/template"
)

// Set at build time with -ldflags "-X main.version=... -X main.commit=...".
var (
	version = "dev"
	commit  = "unknown"
)

// assetsDir holds the Typst binary, fonts and packages (see
// scripts/fetch-assets.sh). It is fixed by the image, so it is not a setting;
// override it with -ldflags "-X main.assetsDir=..." to run from source.
var assetsDir = "/opt/doc-renderer"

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

	assets := render.Assets{Dir: assetsDir}
	chars, err := glyphs.Load(assets.TextFonts()...)
	if err != nil {
		return err
	}
	m := metrics.New()
	renderer, err := render.New(render.Options{
		Assets: assets, Timeout: cfg.RenderTimeout, Concurrency: cfg.RenderConcurrency, Metrics: m,
	})
	if err != nil {
		return err
	}
	catalog, err := template.Load(cfg.TemplatesDir, chars, renderer.Try)
	if err != nil {
		return err
	}
	for _, t := range catalog.Templates() {
		for _, v := range t.Versions {
			logger.Info("template loaded", "template", v.Template, "version", v.Number)
		}
	}
	handler := api.NewRouter(api.Deps{
		Logger: logger, Metrics: m, Catalog: catalog, Renderer: renderer,
		Authenticator: auth.NewVerifier(cfg, auth.VerifierOptions{Logger: logger}),
		Version:       version, Commit: commit,
	})

	rc := ops.RunConfig{
		Logger: logger, API: handler, APIAddr: cfg.ListenAddr,
		DrainDelay: ops.DefaultDrainDelay, ShutdownTimeout: cfg.ShutdownTimeout,
	}
	if cfg.MetricsEnabled() {
		rc.Ops = ops.New(m.Registry, logger, version, commit)
		rc.OpsAddr = cfg.MetricsListenAddr
	}

	// Printed once everything that can fail at startup, except listening, has
	// succeeded.
	attrs := append([]slog.Attr{slog.String("version", version), slog.String("commit", commit)}, cfg.Attrs()...)
	logger.LogAttrs(context.Background(), slog.LevelInfo, "starting", attrs...)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	return ops.Run(ctx, rc)
}
