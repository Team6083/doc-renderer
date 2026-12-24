package ops_test

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/team6083/doc-renderer/internal/httpx"
	"github.com/team6083/doc-renderer/internal/metrics"
	"github.com/team6083/doc-renderer/internal/ops"
)

func get(t *testing.T, url string) (int, string) {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func TestPortsAndGracefulShutdown(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	m := metrics.New()
	mux := httpx.NewMux()
	entered, release := make(chan struct{}), make(chan struct{})
	mux.HandleFunc("GET /slow", func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-release
		w.WriteHeader(http.StatusNoContent)
	})
	addrs := make(chan [2]string, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- ops.Run(ctx, ops.RunConfig{
			Logger: logger, API: httpx.Wrap(mux, httpx.Options{Logger: logger, Metrics: m, Version: "1.2.3", Commit: "abc"}),
			APIAddr: "127.0.0.1:0", Ops: ops.New(m.Registry, logger, "1.2.3", "abc"), OpsAddr: "127.0.0.1:0",
			DrainDelay: 300 * time.Millisecond, ShutdownTimeout: 5 * time.Second,
			OnListen: func(a, o string) { addrs <- [2]string{a, o} },
		})
	}()
	a := <-addrs
	api, opsURL := "http://"+a[0], "http://"+a[1]

	for _, p := range []string{"/healthz", "/readyz", "/metrics"} {
		if code, _ := get(t, api+p); code != http.StatusNotFound {
			t.Errorf("%s on the API port answered %d, want 404", p, code)
		}
		if code, _ := get(t, opsURL+p); code != http.StatusOK {
			t.Errorf("%s on the ops port answered %d, want 200", p, code)
		}
	}
	if _, body := get(t, opsURL+"/metrics"); !strings.Contains(body, `doc_renderer_http_requests_total{method="GET",route="unmatched",status="404"} 3`) ||
		!strings.Contains(body, "go_goroutines") || !strings.Contains(body, "process_") {
		t.Error("expected metrics are missing")
	}

	slow := make(chan int, 1)
	go func() {
		resp, err := http.Get(api + "/slow")
		if err != nil {
			slow <- 0
			return
		}
		_ = resp.Body.Close()
		slow <- resp.StatusCode
	}()
	<-entered
	cancel()
	time.Sleep(100 * time.Millisecond)
	if code, _ := get(t, opsURL+"/readyz"); code != http.StatusServiceUnavailable {
		t.Errorf("readyz while draining = %d, want 503", code)
	}
	if code, _ := get(t, opsURL+"/healthz"); code != http.StatusOK {
		t.Errorf("healthz while draining = %d, want 200", code)
	}
	if code, _ := get(t, api+"/still-served"); code != http.StatusNotFound {
		t.Errorf("new requests while draining = %d", code)
	}
	time.Sleep(400 * time.Millisecond)
	close(release)
	if code := <-slow; code != http.StatusNoContent {
		t.Errorf("in-flight request = %d, want 204", code)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if strings.Contains(logs.String(), "/healthz") {
		t.Error("successful health checks must not be logged")
	}
}
