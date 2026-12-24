package httpx_test

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/team6083/doc-renderer/internal/httpx"
)

func serve(t *testing.T, r *http.Request) (*httptest.ResponseRecorder, string) {
	t.Helper()
	var logs bytes.Buffer
	mux := httpx.NewMux()
	mux.HandleFunc("GET /items/{id}", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })
	mux.HandleFunc("GET /panic", func(http.ResponseWriter, *http.Request) { panic("SECRET-VALUE") })
	h := httpx.Wrap(mux, httpx.Options{Logger: slog.New(slog.NewJSONHandler(&logs, nil)), Version: "1.0.0", Commit: "abc"})
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w, logs.String()
}

func errorCode(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct{ Error struct{ Code string } }
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("%v: %s", err, w.Body)
	}
	return body.Error.Code
}

func TestStandardHeadersAndAccessLog(t *testing.T) {
	r := httptest.NewRequest("GET", "/items/7?token=SECRET-VALUE", nil)
	r.Header.Set("X-Request-ID", "req-1")
	r.Header.Set("Authorization", "Bearer SECRET-VALUE")
	w, logs := serve(t, r)
	for k, v := range map[string]string{"X-Request-ID": "req-1", "X-App-Version": "1.0.0", "X-App-Commit": "abc", "X-Content-Type-Options": "nosniff"} {
		if got := w.Header().Get(k); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
	for _, want := range []string{`"msg":"http_request"`, `"route":"/items/{id}"`, `"method":"GET"`, `"status":204`, `"duration_ms":`, `"request_id":"req-1"`} {
		if !strings.Contains(logs, want) {
			t.Errorf("access log lacks %s: %s", want, logs)
		}
	}
	if strings.Contains(logs, "SECRET-VALUE") {
		t.Errorf("access log leaks: %s", logs)
	}
}

func TestInvalidRequestIDIsReplaced(t *testing.T) {
	r := httptest.NewRequest("GET", "/items/7", nil)
	r.Header.Set("X-Request-ID", "bad id\"")
	w, _ := serve(t, r)
	if got := w.Header().Get("X-Request-ID"); len(got) != 32 {
		t.Fatalf("request id = %q", got)
	}
}

func TestUnmatchedRoutesUseTheEnvelope(t *testing.T) {
	w, _ := serve(t, httptest.NewRequest("GET", "/nope", nil))
	if w.Code != 404 || errorCode(t, w) != "not_found" {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	w, _ = serve(t, httptest.NewRequest("DELETE", "/items/7", nil))
	if w.Code != 405 || errorCode(t, w) != "method_not_allowed" || w.Header().Get("Allow") != "GET, HEAD" {
		t.Errorf("%d %v %s", w.Code, w.Header(), w.Body)
	}
}

func TestPanicIsHiddenAndNotLogged(t *testing.T) {
	w, logs := serve(t, httptest.NewRequest("GET", "/panic", nil))
	if w.Code != 500 || errorCode(t, w) != "internal_error" {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	if !strings.Contains(logs, `"panic_type":"string"`) || strings.Contains(logs, "SECRET-VALUE") || strings.Contains(w.Body.String(), "SECRET-VALUE") {
		t.Errorf("panic handling: %s", logs)
	}
}
