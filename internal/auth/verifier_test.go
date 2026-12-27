package auth_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/team6083/doc-renderer/internal/auth"
	"github.com/team6083/doc-renderer/internal/testutil"
)

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

// setup returns a verifier with the given ALLOWED_ROLES ("" for no restriction).
func setup(t *testing.T, roles string) (*testutil.Issuer, *auth.Verifier, *clock) {
	t.Helper()
	iss := testutil.NewIssuer(t)
	cfg := testutil.Config(t, iss.URL, map[string]string{"ALLOWED_ROLES": roles})
	clk := &clock{t: time.Now()}
	v := auth.NewVerifier(cfg, auth.VerifierOptions{Now: clk.now, Logger: slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))})
	return iss, v, clk
}

func wantKind(t *testing.T, err error, kind error) {
	t.Helper()
	if !errors.Is(err, kind) {
		t.Fatalf("err = %v, want kind %v", err, kind)
	}
}

func TestStartupDoesNotContactIdP(t *testing.T) {
	iss, _, _ := setup(t, "")
	if iss.DiscoveryFetches() != 0 || iss.JWKSFetches() != 0 {
		t.Fatal("verifier contacted the IdP before the first verification")
	}
}

func TestValidToken(t *testing.T) {
	iss, v, _ := setup(t, "")
	tk := iss.Token("u1")
	p, err := v.Verify(context.Background(), iss.Sign(t, tk))
	if err != nil {
		t.Fatal(err)
	}
	if p.Sub != "u1" {
		t.Fatalf("%+v", p)
	}
	if iss.DiscoveryFetches() != 1 || iss.JWKSFetches() != 1 {
		t.Fatal("expected one fetch each")
	}
	if _, err := v.Verify(context.Background(), iss.Sign(t, tk)); err != nil || iss.JWKSFetches() != 1 {
		t.Fatalf("second verification should use the cache: %v", err)
	}
}

func TestRejections(t *testing.T) {
	iss, v, _ := setup(t, "")
	mk := func(f func(*testutil.Token)) string {
		tk := iss.Token("u1")
		f(&tk)
		return iss.Sign(t, tk)
	}
	none := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none","typ":"JWT"}`)) + "." +
		base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"u1","iss":"`+iss.URL+`","aud":"`+testutil.Audience+`","typ":"Bearer"}`)) + "."
	cases := map[string]string{
		"wrong aud":       iss.WrongAudience(t, "u1"),
		"wrong iss":       iss.WrongIssuer(t, "u1"),
		"expired":         iss.Expired(t, "u1"),
		"nbf future":      mk(func(tk *testutil.Token) { tk.NotBefore = time.Now().Add(5 * time.Minute) }),
		"typ ID":          iss.IDToken(t, "u1"),
		"typ Refresh":     mk(func(tk *testutil.Token) { tk.Typ = "Refresh" }),
		"typ Offline":     mk(func(tk *testutil.Token) { tk.Typ = "Offline" }),
		"typ missing":     mk(func(tk *testutil.Token) { tk.Typ = "" }),
		"HS256":           iss.HS256(t, "u1"),
		"alg none":        none,
		"no sub":          iss.NoSubject(t),
		"no exp":          mk(func(tk *testutil.Token) { tk.Expiry = time.Time{} }),
		"unknown kid":     mk(func(tk *testutil.Token) { tk.KID = "nope" }),
		"garbage":         "not.a.jwt",
		"empty":           "",
		"aud only others": mk(func(tk *testutil.Token) { tk.Audience = []string{"a", "b"} }),
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := v.Verify(context.Background(), raw)
			wantKind(t, err, auth.ErrUnauthenticated)
			if auth.AsAPIError(err).Status != http.StatusUnauthorized || auth.AsAPIError(err).Code != "unauthenticated" {
				t.Fatalf("api error = %+v", auth.AsAPIError(err))
			}
		})
	}
}

func TestSkewAndMultiAudience(t *testing.T) {
	iss, v, _ := setup(t, "")
	tk := iss.Token("u1")
	tk.NotBefore = time.Now().Add(30 * time.Second) // inside the 60s skew
	if _, err := v.Verify(context.Background(), iss.Sign(t, tk)); err != nil {
		t.Fatalf("nbf within skew rejected: %v", err)
	}
	tk = iss.Token("u1")
	tk.Expiry = time.Now().Add(-30 * time.Second)
	if _, err := v.Verify(context.Background(), iss.Sign(t, tk)); err != nil {
		t.Fatalf("exp within skew rejected: %v", err)
	}
	tk = iss.Token("u1")
	tk.Audience = []string{"other", testutil.Audience}
	if _, err := v.Verify(context.Background(), iss.Sign(t, tk)); err != nil {
		t.Fatalf("multi-valued aud rejected: %v", err)
	}
}

func TestUnknownKidRefetchAndRotation(t *testing.T) {
	iss, v, clk := setup(t, "")
	ctx := context.Background()
	if _, err := v.Verify(ctx, iss.Sign(t, iss.Token("u1"))); err != nil {
		t.Fatal(err)
	}
	iss.RotateKey(t)
	if _, err := v.Verify(ctx, iss.Sign(t, iss.Token("u1"))); err != nil {
		t.Fatalf("token with a rotated key rejected: %v", err)
	}
	if got := iss.JWKSFetches(); got != 2 {
		t.Fatalf("jwks fetches = %d, want 2", got)
	}
	bogus := func() error {
		tk := iss.Token("u1")
		tk.KID = "bogus"
		_, err := v.Verify(ctx, iss.Sign(t, tk))
		return err
	}
	// Within a minute of the last refetch: no new fetch.
	for i := 0; i < 5; i++ {
		wantKind(t, bogus(), auth.ErrUnauthenticated)
	}
	if got := iss.JWKSFetches(); got != 2 {
		t.Fatalf("refetch not rate limited: %d fetches", got)
	}
	clk.advance(auth.RefetchInterval + time.Second)
	wantKind(t, bogus(), auth.ErrUnauthenticated)
	wantKind(t, bogus(), auth.ErrUnauthenticated)
	if got := iss.JWKSFetches(); got != 3 {
		t.Fatalf("fetches = %d, want 3", got)
	}
	if iss.DiscoveryFetches() != 1 {
		t.Fatalf("discovery fetched %d times", iss.DiscoveryFetches())
	}
}

func TestStaleKeysAreReloadedAndRetiredKeysRejected(t *testing.T) {
	iss, v, clk := setup(t, "")
	ctx := context.Background()
	tk := iss.Token("u1")
	tk.Expiry = time.Now().Add(2 * auth.KeyMaxAge)
	old := iss.Sign(t, tk)
	if _, err := v.Verify(ctx, old); err != nil {
		t.Fatal(err)
	}
	iss.RotateKey(t)
	iss.RetireOldKeys()

	// Before KeyMaxAge the cached keys are trusted as they are.
	clk.advance(auth.KeyMaxAge - time.Second)
	if _, err := v.Verify(ctx, old); err != nil {
		t.Fatalf("fresh keys not used: %v", err)
	}
	if got := iss.JWKSFetches(); got != 1 {
		t.Fatalf("jwks fetches = %d before the keys went stale, want 1", got)
	}

	// After it, a request triggers a background reload; once that is done the
	// retired key is rejected.
	clk.advance(2 * time.Second)
	deadline := time.Now().Add(5 * time.Second)
	for {
		_, err := v.Verify(ctx, old)
		if errors.Is(err, auth.ErrUnauthenticated) {
			break
		}
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if time.Now().After(deadline) {
			t.Fatal("a retired key was still accepted after KeyMaxAge")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := v.Verify(ctx, iss.Sign(t, iss.Token("u1"))); err != nil {
		t.Fatalf("current key rejected after the reload: %v", err)
	}
	if got := iss.JWKSFetches(); got != 2 {
		t.Fatalf("jwks fetches = %d, want 2", got)
	}
}

func TestStaleKeysKeptWhileIdPDown(t *testing.T) {
	iss, v, clk := setup(t, "")
	ctx := context.Background()
	verify := func() {
		t.Helper()
		if _, err := v.Verify(ctx, iss.Sign(t, iss.Token("u1"))); err != nil {
			t.Fatalf("stale keys dropped while the IdP is down: %v", err)
		}
	}
	verify()
	iss.SetDown(true)
	clk.advance(auth.KeyMaxAge + time.Second)
	verify() // starts the reload, which fails
	deadline := time.Now().Add(5 * time.Second)
	for iss.JWKSFetches() < 2 {
		if time.Now().After(deadline) {
			t.Fatal("no reload attempted after KeyMaxAge")
		}
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond) // let the failed reload finish
	for i := 0; i < 10; i++ {
		verify()
	}
	time.Sleep(50 * time.Millisecond)
	// One reload attempt, not one per request (RefetchInterval).
	if got := iss.JWKSFetches(); got != 2 {
		t.Fatalf("jwks fetches = %d, want 2 (initial load and one failed reload)", got)
	}
}

func TestEmptyJWKSKeepsKeysAndIsLogged(t *testing.T) {
	iss := testutil.NewIssuer(t)
	clk := &clock{t: time.Now()}
	logged := make(chan string, 10)
	v := auth.NewVerifier(testutil.Config(t, iss.URL, map[string]string{"ALLOWED_ROLES": ""}), auth.VerifierOptions{
		Now: clk.now, Logger: slog.New(slog.NewTextHandler(chanWriter(logged), nil)),
	})
	ctx := context.Background()
	tk := iss.Token("u1")
	tk.Expiry = time.Now().Add(2 * auth.KeyMaxAge)
	raw := iss.Sign(t, tk)
	if _, err := v.Verify(ctx, raw); err != nil {
		t.Fatal(err)
	}
	iss.RetireAllKeys()
	clk.advance(auth.KeyMaxAge + time.Second)
	if _, err := v.Verify(ctx, raw); err != nil { // starts the reload
		t.Fatal(err)
	}
	select {
	case l := <-logged:
		if !strings.Contains(l, "level=WARN") || !strings.Contains(l, "JWKS has no usable signing keys") || !strings.Contains(l, "cached=true") {
			t.Fatalf("unexpected log line: %s", l)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a JWKS without usable keys was not logged")
	}
	if _, err := v.Verify(ctx, raw); err != nil {
		t.Fatalf("cached keys dropped: %v", err)
	}
}

// chanWriter sends each log line to a channel.
type chanWriter chan string

func (c chanWriter) Write(p []byte) (int, error) { c <- string(p); return len(p), nil }

func TestIdPDownWithCache(t *testing.T) {
	iss, v, clk := setup(t, "")
	ctx := context.Background()
	if _, err := v.Verify(ctx, iss.Sign(t, iss.Token("u1"))); err != nil {
		t.Fatal(err)
	}
	iss.SetDown(true)
	if _, err := v.Verify(ctx, iss.Sign(t, iss.Token("u1"))); err != nil {
		t.Fatalf("cached keys not used while IdP is down: %v", err)
	}
	// Unknown kid while down: refetch fails, old cache kept, 401 not 503.
	tk := iss.Token("u1")
	tk.KID = "other"
	_, err := v.Verify(ctx, iss.Sign(t, tk))
	wantKind(t, err, auth.ErrUnauthenticated)
	clk.advance(2 * time.Minute)
	if _, err := v.Verify(ctx, iss.Sign(t, iss.Token("u1"))); err != nil {
		t.Fatalf("old cache dropped after failed refetch: %v", err)
	}
}

func TestIdPDownWithoutCache(t *testing.T) {
	iss, v, clk := setup(t, "")
	ctx := context.Background()
	iss.SetDown(true)
	raw := iss.Sign(t, iss.Token("u1"))
	_, err := v.Verify(ctx, raw)
	wantKind(t, err, auth.ErrUpstream)
	if ae := auth.AsAPIError(err); ae.Status != http.StatusServiceUnavailable || ae.Code != "upstream_unavailable" {
		t.Fatalf("api error = %+v", ae)
	}
	// Retry backoff: no extra hit on the IdP for immediate retries.
	hits := iss.DiscoveryFetches()
	_, err = v.Verify(ctx, raw)
	wantKind(t, err, auth.ErrUpstream)
	if iss.DiscoveryFetches() != hits {
		t.Fatal("IdP contacted again during backoff")
	}
	iss.SetDown(false)
	clk.advance(10 * time.Second)
	if _, err := v.Verify(ctx, raw); err != nil {
		t.Fatalf("did not recover after the IdP came back: %v", err)
	}
}

func TestFetchSurvivesADisconnectingCaller(t *testing.T) {
	iss, v, _ := setup(t, "")
	raw := iss.Sign(t, iss.Token("u1"))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := v.Verify(ctx, raw); err != nil {
		t.Fatalf("a canceled request spoiled the shared key fetch: %v", err)
	}
}

func TestRoles(t *testing.T) {
	iss, v, _ := setup(t, "staff,portal:user")
	for name, tc := range map[string]struct {
		realm  []string
		client map[string][]string
		ok     bool
	}{
		"none":                              {nil, nil, false},
		"other realm role":                  {[]string{"other"}, nil, false},
		"realm role":                        {[]string{"noise", "staff"}, nil, true},
		"client role":                       {nil, map[string][]string{"portal": {"x", "user"}}, true},
		"realm role name on a client":       {nil, map[string][]string{"x": {"staff"}}, false},
		"client role name in the realm":     {[]string{"user", "portal:user"}, nil, false},
		"client role on a different client": {nil, map[string][]string{"other": {"user"}}, false},
	} {
		tk := iss.Token("u1")
		tk.RealmRoles, tk.ResourceAccess = tc.realm, tc.client
		_, err := v.Verify(context.Background(), iss.Sign(t, tk))
		if tc.ok && err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if !tc.ok {
			if ae := auth.AsAPIError(err); !errors.Is(err, auth.ErrMissingRole) || ae.Status != 403 || ae.Code != "missing_role" {
				t.Errorf("%s: err = %v", name, err)
			}
		}
	}
}

func TestAuthenticateHeader(t *testing.T) {
	iss, v, _ := setup(t, "")
	do := func(h string) error {
		r := httptest.NewRequest("GET", "/x", nil)
		if h != "" {
			r.Header.Set("Authorization", h)
		}
		_, err := v.Authenticate(r)
		return err
	}
	for _, h := range []string{"", "Basic abc", "Bearer", "Bearer ", "abc"} {
		if err := do(h); !errors.Is(err, auth.ErrUnauthenticated) {
			t.Errorf("%q: %v", h, err)
		}
	}
	if err := do("bearer " + iss.Sign(t, iss.Token("u1"))); err != nil {
		t.Fatal(err)
	}
	if ae := auth.AsAPIError(errors.New("boom")); ae.Status != 500 {
		t.Fatalf("%+v", ae)
	}
}
