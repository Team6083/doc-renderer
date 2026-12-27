// Package api holds the HTTP handlers of the rendering API.
package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/team6083/doc-renderer/internal/auth"
	"github.com/team6083/doc-renderer/internal/httpx"
	"github.com/team6083/doc-renderer/internal/metrics"
	"github.com/team6083/doc-renderer/internal/render"
	"github.com/team6083/doc-renderer/internal/template"
)

// MaxBodyBytes is the request body limit (1 MiB).
const MaxBodyBytes = 1 << 20

// statusClientClosedRequest is only seen in the access log and metrics: the
// caller is gone. The number is nginx's convention.
const statusClientClosedRequest = 499

// Authenticator verifies a request's bearer token and the caller's role.
// Failures are mapped with auth.AsAPIError.
type Authenticator interface {
	Authenticate(r *http.Request) (*auth.Principal, error)
}

// Renderer produces the PDF of a template version.
type Renderer interface {
	Render(ctx context.Context, v *template.Version, data any) ([]byte, error)
}

// Deps is everything the handlers need.
type Deps struct {
	Logger        *slog.Logger
	Metrics       *metrics.Metrics
	Authenticator Authenticator
	Catalog       *template.Catalog
	Renderer      Renderer
	Version       string
	Commit        string
}

type app struct{ Deps }

func newMux(d Deps) *httpx.Mux {
	a := &app{d}
	mux := httpx.NewMux()
	mux.Handle("POST /api/v1/render/{template}", a.authenticated(a.render))
	mux.Handle("GET /api/v1/templates", a.authenticated(a.listTemplates))
	mux.Handle("GET /api/v1/templates/{template}/schema", a.authenticated(a.getSchema))
	return mux
}

// NewRouter returns the API with the shared middleware applied.
func NewRouter(d Deps) http.Handler {
	return httpx.Wrap(newMux(d), httpx.Options{Logger: d.Logger, Metrics: d.Metrics, Version: d.Version, Commit: d.Commit})
}

// RoutePatterns lists the registered routes, for the OpenAPI contract test.
func RoutePatterns() []string { return newMux(Deps{}).Patterns() }

type handler func(w http.ResponseWriter, r *http.Request) error

// authenticated lets only callers with an allowed role through and writes the
// error a handler returns. An error that is not an *httpx.APIError becomes a
// 500 and is logged, so its text must not contain caller data.
func (a *app) authenticated(h handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := a.Authenticator.Authenticate(r); err != nil {
			// Without the reason a misconfigured caller or audience is
			// invisible: the access log only shows 401 or 403.
			a.Logger.LogAttrs(r.Context(), slog.LevelWarn, "authentication failed",
				slog.String("reason", auth.LogReason(err)), slog.String("request_id", httpx.RequestID(r.Context())))
			httpx.WriteError(w, auth.AsAPIError(err))
			return
		}
		err := h(w, r)
		if err == nil {
			return
		}
		var ae *httpx.APIError
		if !errors.As(err, &ae) {
			a.Logger.LogAttrs(r.Context(), slog.LevelError, "request failed",
				slog.String("error", err.Error()), slog.String("request_id", httpx.RequestID(r.Context())))
			ae = httpx.Internal()
		}
		httpx.WriteError(w, ae)
	})
}

type templateItem struct {
	Template string        `json:"template"`
	Versions []versionItem `json:"versions"`
}

type versionItem struct {
	Version     int    `json:"version"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

func (a *app) listTemplates(w http.ResponseWriter, _ *http.Request) error {
	items := []templateItem{}
	for _, t := range a.Catalog.Templates() {
		item := templateItem{Template: t.Name}
		for _, v := range t.Versions {
			item.Versions = append(item.Versions, versionItem{v.Number, v.Name, v.Description})
		}
		items = append(items, item)
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"items": items})
	return nil
}

func (a *app) getSchema(w http.ResponseWriter, r *http.Request) error {
	v, err := a.find(r)
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "application/schema+json")
	_, _ = w.Write(v.Schema)
	return nil
}

// find resolves the template path parameter and the version query parameter.
func (a *app) find(r *http.Request) (*template.Version, error) {
	const field = "version"
	values := r.URL.Query()[field]
	if len(values) == 0 || values[0] == "" {
		return nil, httpx.InvalidField(field, httpx.FieldRequired, "The version query parameter is required.")
	}
	n, err := strconv.Atoi(values[0])
	if err != nil || n < 1 || len(values) > 1 {
		return nil, httpx.InvalidField(field, httpx.FieldInvalid, "Must be a single positive integer.")
	}
	v := a.Catalog.Find(r.PathValue("template"), n)
	if v == nil {
		return nil, httpx.NotFound("No such template or version.")
	}
	return v, nil
}

func (a *app) render(w http.ResponseWriter, r *http.Request) error {
	w.Header().Set("Cache-Control", "no-store")
	v, err := a.find(r)
	if err != nil {
		return err
	}
	// Reading to the end also makes net/http notice when the caller hangs up.
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxBodyBytes))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return httpx.PayloadTooLarge(MaxBodyBytes)
		}
		return httpx.InvalidRequest("The request body could not be read.")
	}
	data, err := template.Decode(raw)
	if err != nil {
		return httpx.InvalidRequest("The request body must be a single JSON value in UTF-8.")
	}
	if fields := v.Validate(data); len(fields) > 0 {
		return httpx.InvalidRequest("Request validation failed.", fields...)
	}

	pdf, err := a.Renderer.Render(r.Context(), v, data)
	if err != nil {
		return a.renderError(w, r, v, err)
	}
	h := w.Header()
	h.Set("Content-Type", "application/pdf")
	h.Set("Content-Length", strconv.Itoa(len(pdf)))
	// Template names are plain ASCII (see package template), so no encoding.
	h.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.pdf"`, v.Template))
	_, _ = w.Write(pdf)
	return nil
}

func (a *app) renderError(w http.ResponseWriter, r *http.Request, v *template.Version, err error) error {
	var ce *render.CompileError
	attrs := []slog.Attr{
		slog.String("template", v.Template), slog.Int("version", v.Number),
		slog.String("request_id", httpx.RequestID(r.Context())),
	}
	switch {
	case errors.Is(err, render.ErrCanceled):
		w.WriteHeader(statusClientClosedRequest)
		return nil
	case errors.Is(err, render.ErrBusy):
		return httpx.RendererBusy()
	case errors.Is(err, render.ErrTimeout):
		a.Logger.LogAttrs(r.Context(), slog.LevelError, "render timed out", attrs...)
		return httpx.RenderTimeout()
	case errors.As(err, &ce):
		attrs = append(attrs, slog.Int("exit_code", ce.ExitCode), slog.String("file", ce.File), slog.Int("line", ce.Line))
		a.Logger.LogAttrs(r.Context(), slog.LevelError, "typst failed", attrs...)
		return httpx.Internal()
	default:
		attrs = append(attrs, slog.String("error", err.Error()))
		a.Logger.LogAttrs(r.Context(), slog.LevelError, "render failed", attrs...)
		return httpx.Internal()
	}
}
