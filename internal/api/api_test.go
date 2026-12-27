package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/team6083/doc-renderer/internal/api"
	"github.com/team6083/doc-renderer/internal/auth"
	"github.com/team6083/doc-renderer/internal/metrics"
	"github.com/team6083/doc-renderer/internal/render"
	"github.com/team6083/doc-renderer/internal/template"
	"github.com/team6083/doc-renderer/internal/testutil"
)

// logBuffer is a bytes.Buffer that handlers may write to concurrently.
type logBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}
func (l *logBuffer) String() string { l.mu.Lock(); defer l.mu.Unlock(); return l.b.String() }

type env struct {
	issuer  *testutil.Issuer
	url     string
	token   string
	logs    *logBuffer
	metrics *metrics.Metrics
	tmp     string
}

type options struct {
	assets  *render.Assets
	timeout time.Duration
	catalog *template.Catalog
}

func newEnv(t *testing.T, o options) *env {
	t.Helper()
	e := &env{issuer: testutil.NewIssuer(t), logs: &logBuffer{}, metrics: metrics.New(), tmp: t.TempDir()}
	if o.assets == nil {
		a := testutil.Assets(t)
		o.assets = &a
	}
	if o.timeout == 0 {
		o.timeout = 30 * time.Second
	}
	if o.catalog == nil {
		o.catalog = testutil.Examples(t)
	}
	logger := slog.New(slog.NewJSONHandler(e.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	r, err := render.New(render.Options{Assets: *o.assets, Timeout: o.timeout, Concurrency: 1, Metrics: e.metrics, TempDir: e.tmp})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(api.NewRouter(api.Deps{
		Logger: logger, Metrics: e.metrics, Catalog: o.catalog, Renderer: r,
		Authenticator: auth.NewVerifier(testutil.Config(t, e.issuer.URL, nil), auth.VerifierOptions{Logger: logger}),
		Version:       "1.2.3", Commit: "abc",
	}))
	t.Cleanup(srv.Close)
	e.url, e.token = srv.URL, e.issuer.CallerToken(t)
	return e
}

type response struct {
	*http.Response
	body []byte
}

func (r response) errorCode(t *testing.T) string {
	t.Helper()
	code, _ := r.error(t)
	return code
}

// error returns the error code and "field code" of every field error.
func (r response) error(t *testing.T) (string, []string) {
	t.Helper()
	var v struct {
		Error struct {
			Code    string
			Details struct {
				Fields []struct{ Field, Code string }
			}
		}
	}
	if err := json.Unmarshal(r.body, &v); err != nil {
		t.Fatalf("%v: %s", err, r.body)
	}
	var fields []string
	for _, f := range v.Error.Details.Fields {
		fields = append(fields, f.Field+" "+f.Code)
	}
	return v.Error.Code, fields
}

// do sends a request with the given token and checks the answer against
// api/openapi.yaml.
func (e *env) do(t *testing.T, method, path, token, body string) response {
	t.Helper()
	newRequest := func() *http.Request {
		req, err := http.NewRequest(method, e.url+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		return req
	}
	resp, err := http.DefaultClient.Do(newRequest())
	if err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	resp.Body = io.NopCloser(bytes.NewReader(raw))
	checkResponse(t, newRequest(), resp)
	if resp.Header.Get("X-Request-ID") == "" || resp.Header.Get("X-App-Version") != "1.2.3" || resp.Header.Get("X-App-Commit") != "abc" ||
		resp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("standard headers are missing: %v", resp.Header)
	}
	return response{resp, raw}
}

const receiptPath = "/api/v1/render/receipt?version=1"

func receipt(t *testing.T, change map[string]any) string {
	t.Helper()
	m := map[string]any{"number": "TEST-2501-001", "className": "測試班", "payerName": "王小明", "itemName": "測試課程", "amount": "2500", "year": 2026}
	for k, v := range change {
		m[k] = v
	}
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestRender(t *testing.T) {
	e := newEnv(t, options{})
	r := e.do(t, "POST", receiptPath, e.token, receipt(t, nil))
	if r.StatusCode != 200 || !bytes.HasPrefix(r.body, []byte("%PDF-")) {
		t.Fatalf("%d %.200s", r.StatusCode, r.body)
	}
	for k, want := range map[string]string{
		"Content-Type": "application/pdf", "Content-Disposition": `attachment; filename="receipt.pdf"`, "Cache-Control": "no-store",
	} {
		if got := r.Header.Get(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
}

func TestListTemplates(t *testing.T) {
	e := newEnv(t, options{})
	r := e.do(t, "GET", "/api/v1/templates", e.token, "")
	var got struct {
		Items []struct {
			Template string
			Versions []struct {
				Version           int
				Name, Description string
			}
		}
	}
	if err := json.Unmarshal(r.body, &got); err != nil || r.StatusCode != 200 {
		t.Fatalf("%d %v", r.StatusCode, err)
	}
	if len(got.Items) != 2 || got.Items[1].Template != "receipt" || got.Items[1].Versions[0].Version != 1 || got.Items[1].Versions[0].Name != "收據" {
		t.Fatalf("%s", r.body)
	}
}

func TestGetSchema(t *testing.T) {
	e := newEnv(t, options{})
	r := e.do(t, "GET", "/api/v1/templates/receipt/schema?version=1", e.token, "")
	want, err := os.ReadFile(filepath.Join(testutil.ExampleTemplates(), "receipt", "v1", "schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	if r.StatusCode != 200 || r.Header.Get("Content-Type") != "application/schema+json" || !bytes.Equal(r.body, want) {
		t.Fatalf("%d %v", r.StatusCode, r.Header)
	}
}

func TestAuthentication(t *testing.T) {
	e := newEnv(t, options{})
	noRole := e.issuer.Sign(t, e.issuer.Token("u"))
	for _, tc := range []struct {
		name, token string
		status      int
		code        string
	}{
		{"none", "", 401, "unauthenticated"},
		{"garbage", "x.y.z", 401, "unauthenticated"},
		{"expired", e.issuer.Expired(t, "u"), 401, "unauthenticated"},
		{"wrong audience", e.issuer.WrongAudience(t, "u"), 401, "unauthenticated"},
		{"id token", e.issuer.IDToken(t, "u"), 401, "unauthenticated"},
		{"no role", noRole, 403, "missing_role"},
	} {
		for _, ep := range [][2]string{{"POST", receiptPath}, {"GET", "/api/v1/templates"}, {"GET", "/api/v1/templates/receipt/schema?version=1"}} {
			body := ""
			if ep[0] == "POST" {
				body = receipt(t, nil)
			}
			r := e.do(t, ep[0], ep[1], tc.token, body)
			if r.StatusCode != tc.status || r.errorCode(t) != tc.code {
				t.Errorf("%s, %s: %d %s", tc.name, ep[1], r.StatusCode, r.body)
			}
		}
	}
}

func TestAuthenticationFailureReasonIsLogged(t *testing.T) {
	e := newEnv(t, options{})
	if r := e.do(t, "GET", "/api/v1/templates", e.issuer.WrongAudience(t, "u"), ""); r.StatusCode != 401 {
		t.Fatalf("%d %s", r.StatusCode, r.body)
	}
	if l := e.logs.String(); !strings.Contains(l, `"msg":"authentication failed"`) || !strings.Contains(l, "aud does not contain OIDC_AUDIENCE") {
		t.Fatalf("the log does not say why the token was rejected:\n%s", l)
	}
}

func TestIdentityProviderDown(t *testing.T) {
	e := newEnv(t, options{})
	e.issuer.SetDown(true)
	r := e.do(t, "GET", "/api/v1/templates", e.token, "")
	if r.StatusCode != 503 || r.errorCode(t) != "upstream_unavailable" {
		t.Fatalf("%d %s", r.StatusCode, r.body)
	}
}

func TestVersionAndTemplateErrors(t *testing.T) {
	e := newEnv(t, options{})
	for query, want := range map[string]struct {
		status int
		code   string
	}{
		"receipt":                     {400, "invalid_request"},
		"receipt?version=":            {400, "invalid_request"},
		"receipt?version=latest":      {400, "invalid_request"},
		"receipt?version=0":           {400, "invalid_request"},
		"receipt?version=1&version=2": {400, "invalid_request"},
		"receipt?version=2":           {404, "not_found"},
		"nope?version=1":              {404, "not_found"},
		"..%2freceipt?version=1":      {404, "not_found"},
	} {
		name, q, _ := strings.Cut(query, "?")
		for _, r := range []response{
			e.do(t, "POST", "/api/v1/render/"+query, e.token, receipt(t, nil)),
			e.do(t, "GET", "/api/v1/templates/"+name+"/schema?"+q, e.token, ""),
		} {
			code, fields := r.error(t)
			if r.StatusCode != want.status || code != want.code {
				t.Errorf("%s: %d %s", query, r.StatusCode, r.body)
			}
			if want.status == 400 && (len(fields) != 1 || !strings.HasPrefix(fields[0], "version ")) {
				t.Errorf("%s: fields = %q", query, fields)
			}
		}
	}
}

func TestInvalidBodies(t *testing.T) {
	e := newEnv(t, options{})
	for name, tc := range map[string]struct {
		body   string
		fields string
	}{
		"empty":     {"", ""},
		"malformed": {"{", ""},
		"trailing":  {receipt(t, nil) + "{}", ""},
		"array":     {"[]", "$ invalid"},
		"fields":    {receipt(t, map[string]any{"payerName": "王😀", "extra": 1, "year": "x"}), "extra unknown_field,payerName unsupported_character,year invalid"},
	} {
		r := e.do(t, "POST", receiptPath, e.token, tc.body)
		code, fields := r.error(t)
		if r.StatusCode != 400 || code != "invalid_request" || strings.Join(fields, ",") != tc.fields {
			t.Errorf("%s: %d %s", name, r.StatusCode, r.body)
		}
	}
}

func TestBodyLimit(t *testing.T) {
	e := newEnv(t, options{})
	pad := func(n int) string {
		s := receipt(t, nil)
		return s + strings.Repeat(" ", n-len(s))
	}
	if r := e.do(t, "POST", receiptPath, e.token, pad(api.MaxBodyBytes)); r.StatusCode != 200 {
		t.Errorf("exactly 1 MiB: %d %s", r.StatusCode, r.body)
	}
	if r := e.do(t, "POST", receiptPath, e.token, pad(api.MaxBodyBytes+1)); r.StatusCode != 413 || r.errorCode(t) != "payload_too_large" {
		t.Errorf("over 1 MiB: %d %s", r.StatusCode, r.body)
	}
}

func hanging(t *testing.T) (*render.Assets, string) {
	started := filepath.Join(t.TempDir(), "started")
	a := testutil.FakeTypst(t, "echo x > "+started+"; exec /bin/sleep 60")
	return &a, started
}

func waitUntil(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 500 {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting until %s", what)
}

func exists(path string) bool { _, err := os.Stat(path); return err == nil }

func TestTimeoutAndBusy(t *testing.T) {
	assets, started := hanging(t)
	e := newEnv(t, options{assets: assets, timeout: time.Second})
	first := make(chan response, 1)
	go func() { first <- e.do(t, "POST", receiptPath, e.token, receipt(t, nil)) }()
	waitUntil(t, "the first render runs", func() bool { return exists(started) })

	// Occupy the slot again as soon as it is free, so that a waiting request
	// ends as busy or, if it wins the slot, as a timeout.
	r := e.do(t, "POST", receiptPath, e.token, receipt(t, nil))
	if code := r.errorCode(t); (r.StatusCode != 503 || code != "renderer_busy") && (r.StatusCode != 504 || code != "render_timeout") {
		t.Errorf("second: %d %s", r.StatusCode, r.body)
	}
	if r := <-first; r.StatusCode != 504 || r.errorCode(t) != "render_timeout" {
		t.Errorf("first: %d %s", r.StatusCode, r.body)
	}
}

type busyRenderer struct{}

func (busyRenderer) Render(context.Context, *template.Version, any) ([]byte, error) {
	return nil, render.ErrBusy
}

type allowAll struct{}

func (allowAll) Authenticate(*http.Request) (*auth.Principal, error) { return &auth.Principal{}, nil }

func TestBusy(t *testing.T) {
	h := api.NewRouter(api.Deps{Logger: slog.New(slog.DiscardHandler), Catalog: testutil.Examples(t), Renderer: busyRenderer{}, Authenticator: allowAll{}})
	req := httptest.NewRequest("POST", receiptPath, strings.NewReader(receipt(t, nil)))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	checkResponse(t, req, w.Result())
	if w.Code != 503 || !strings.Contains(w.Body.String(), `"renderer_busy"`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestCallerDisconnect(t *testing.T) {
	assets, started := hanging(t)
	e := newEnv(t, options{assets: assets})
	ctx, cancel := context.WithCancel(context.Background())
	req, err := http.NewRequestWithContext(ctx, "POST", e.url+receiptPath, strings.NewReader(receipt(t, nil)))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+e.token)
	go func() {
		waitUntil(t, "the render runs", func() bool { return exists(started) })
		cancel()
	}()
	if resp, err := http.DefaultClient.Do(req); err == nil {
		_ = resp.Body.Close()
		t.Fatal("the request succeeded")
	}
	waitUntil(t, "the request is logged", func() bool { return strings.Contains(e.logs.String(), `"status":499`) })
	if left, _ := os.ReadDir(e.tmp); len(left) != 0 {
		t.Errorf("work directories left behind: %v", left)
	}
}

// Nothing the caller sends may reach the log, whatever goes wrong.
func TestLogsContainNoCallerData(t *testing.T) {
	const secret = "SECRETVALUE"
	root := t.TempDir()
	for name, content := range map[string]string{
		"template.json": `{"name":"N","description":"D"}`, "sample.json": `{}`,
		"main.typ":    "\n#panic(json(\"data.json\").a)",
		"schema.json": `{"$schema":"https://json-schema.org/draft/2020-12/schema","type":"object","additionalProperties":false,"properties":{"a":{"type":"string","maxLength":100}}}`,
	} {
		dir := filepath.Join(root, "broken", "v1")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	catalog, err := template.Load(root, testutil.Glyphs(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	const path = "/api/v1/render/broken?version=1"
	body := `{"a":"` + secret + `"}`

	check := func(e *env, status int, path, token, body string) {
		t.Helper()
		if r := e.do(t, "POST", path, token, body); r.StatusCode != status {
			t.Errorf("status = %d, want %d: %s", r.StatusCode, status, r.body)
		} else if status >= 500 && strings.Contains(string(r.body), secret) {
			t.Errorf("a %d answer repeats data: %s", status, r.body)
		}
		if strings.Contains(e.logs.String(), secret) {
			t.Errorf("status %d: the log contains caller data:\n%s", status, e.logs)
		}
	}
	e := newEnv(t, options{catalog: catalog})
	check(e, 500, path, e.token, body)
	if l := e.logs.String(); !strings.Contains(l, `"msg":"typst failed"`) || !strings.Contains(l, `"file":"main.typ","line":2`) || !strings.Contains(l, `"exit_code":1`) {
		t.Errorf("the log does not locate the error:\n%s", l)
	}
	check(e, 400, path, e.token, `{"a":1,"`+secret+`":"`+secret+`"}`)
	check(e, 400, path, e.token, `{"a":"`+secret+`😀"}`)
	check(e, 400, path, e.token, `{"a":"`+secret)
	check(e, 413, path, e.token, `{"a":"`+secret+strings.Repeat("x", api.MaxBodyBytes)+`"}`)
	check(e, 404, "/api/v1/render/"+secret+"?version=1&q="+secret, e.token, body)
	check(e, 401, path, secret, body)

	assets, _ := hanging(t)
	slow := newEnv(t, options{catalog: catalog, assets: assets, timeout: 200 * time.Millisecond})
	check(slow, 504, path, slow.token, body)
}
