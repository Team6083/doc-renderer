// Package auth verifies bearer access tokens and checks the caller's roles.
package auth

import (
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"

	"github.com/team6083/doc-renderer/internal/config"
)

const (
	// RefetchInterval is the minimum time between two JWKS refetches caused by
	// unknown key ids (process-wide).
	RefetchInterval = time.Minute
	// KeyMaxAge is how long a loaded JWKS is used before it is reloaded in the
	// background, so keys the IdP has removed stop being accepted.
	KeyMaxAge = 15 * time.Minute
	// initialBackoff limits how often a verifier with no usable keys retries
	// the IdP, so a down IdP is not hit by every request.
	initialBackoff = 5 * time.Second
	fetchTimeout   = 10 * time.Second
	maxFetchBody   = 1 << 20
)

// parseAlgs is the set of algorithms the JWT parser will even look at: the
// asymmetric ones. "none" and HS* are never in it. Which of them is actually
// accepted for a token is decided by the JWKS key, not by the token header.
var parseAlgs = []jose.SignatureAlgorithm{
	jose.RS256, jose.RS384, jose.RS512, jose.PS256, jose.PS384, jose.PS512,
	jose.ES256, jose.ES384, jose.ES512, jose.EdDSA,
}

// VerifierOptions are optional Verifier settings.
type VerifierOptions struct {
	Logger     *slog.Logger
	HTTPClient *http.Client
	// Now overrides the clock (tests).
	Now func() time.Time
}

// Verifier validates access tokens against the configured issuer. It contacts
// the IdP lazily, on the first verification.
type Verifier struct {
	cfg    *config.Config
	log    *slog.Logger
	client *http.Client
	now    func() time.Time

	fetchMu     sync.Mutex // serializes fetches
	mu          sync.RWMutex
	keys        []usableKey
	loaded      bool
	jwksURI     string
	lastRefetch time.Time // last unknown-kid refetch attempt
	lastFailure time.Time // last failed initial load
	loadedAt    time.Time // when keys were last loaded

	refreshing atomic.Bool // a background reload is running
}

type usableKey struct {
	key jose.JSONWebKey
	alg jose.SignatureAlgorithm
}

// NewVerifier builds a verifier; it performs no network I/O.
func NewVerifier(cfg *config.Config, opts VerifierOptions) *Verifier {
	v := &Verifier{cfg: cfg, log: opts.Logger, client: opts.HTTPClient, now: opts.Now}
	if v.log == nil {
		v.log = slog.Default()
	}
	if v.client == nil {
		v.client = &http.Client{Timeout: fetchTimeout}
	}
	if v.now == nil {
		v.now = time.Now
	}
	return v
}

type tokenClaims struct {
	Typ         string `json:"typ"`
	RealmAccess struct {
		Roles []string `json:"roles"`
	} `json:"realm_access"`
	ResourceAccess map[string]struct {
		Roles []string `json:"roles"`
	} `json:"resource_access"`
}

// Principal is an authenticated caller that may use the service.
type Principal struct{ Sub string }

// Verify checks raw as an access token and returns the caller. Errors are *Error values: ErrUnauthenticated, ErrMissingRole or
// ErrUpstream.
func (v *Verifier) Verify(ctx context.Context, raw string) (*Principal, error) {
	tok, err := jwt.ParseSigned(raw, parseAlgs)
	if err != nil {
		return nil, unauthenticated("unparseable token", err)
	}
	if len(tok.Headers) != 1 {
		return nil, unauthenticated("unexpected signature count", nil)
	}
	hdr := tok.Headers[0]

	key, err := v.keyFor(ctx, hdr.KeyID)
	if err != nil {
		return nil, err
	}
	// The algorithm must be the one the IdP publishes for this key; the
	// header only has to agree with it.
	if hdr.Algorithm != string(key.alg) {
		return nil, unauthenticated("algorithm does not match the key", nil)
	}

	var std jwt.Claims
	var claims tokenClaims
	if err := tok.Claims(key.key.Key, &std, &claims); err != nil {
		return nil, unauthenticated("signature or claims invalid", err)
	}
	if std.Expiry == nil {
		return nil, unauthenticated("exp missing", nil)
	}
	err = std.ValidateWithLeeway(jwt.Expected{
		Issuer:      v.cfg.OIDCIssuer,
		AnyAudience: jwt.Audience{v.cfg.OIDCAudience},
		Time:        v.now(),
	}, v.cfg.OIDCClockSkew)
	if err != nil {
		return nil, unauthenticated(claimFailure(err), err)
	}
	if std.Subject == "" {
		return nil, unauthenticated("sub missing", nil)
	}
	if claims.Typ != "Bearer" {
		return nil, unauthenticated(fmt.Sprintf("token typ %q is not Bearer", claims.Typ), nil)
	}

	if !v.allowed(&claims) {
		return nil, &Error{Kind: ErrMissingRole, Reason: "no ALLOWED_ROLES role"}
	}
	return &Principal{Sub: std.Subject}, nil
}

// claimFailure names the failed standard claim check in fixed words, so the
// reason can be logged.
func claimFailure(err error) string {
	switch {
	case errors.Is(err, jwt.ErrInvalidIssuer):
		return "iss does not match OIDC_ISSUER"
	case errors.Is(err, jwt.ErrInvalidAudience):
		return "aud does not contain OIDC_AUDIENCE"
	case errors.Is(err, jwt.ErrExpired):
		return "token expired"
	case errors.Is(err, jwt.ErrNotValidYet):
		return "token not valid yet (nbf)"
	case errors.Is(err, jwt.ErrIssuedInTheFuture):
		return "token issued in the future (iat)"
	default:
		return "claim check failed"
	}
}

// allowed reports whether the token has any of ALLOWED_ROLES, or whether there
// is no restriction.
func (v *Verifier) allowed(c *tokenClaims) bool {
	want := v.cfg.AllowedRoles
	if want == nil {
		return true
	}
	for _, r := range want.Realm {
		if slices.Contains(c.RealmAccess.Roles, r) {
			return true
		}
	}
	for _, r := range want.Client {
		if slices.Contains(c.ResourceAccess[r.Client].Roles, r.Role) {
			return true
		}
	}
	return false
}

// keyFor finds the signing key for kid, loading the JWKS on first use and
// refetching (at most once per RefetchInterval) for unknown kids.
func (v *Verifier) keyFor(ctx context.Context, kid string) (usableKey, error) {
	if !v.isLoaded() {
		if err := v.refresh(ctx, true); err != nil {
			return usableKey{}, err
		}
	}
	v.refreshIfStale(ctx)
	if k, ok := v.find(kid); ok {
		return k, nil
	}
	_ = v.refresh(ctx, false) // failure keeps the old cache
	if k, ok := v.find(kid); ok {
		return k, nil
	}
	return usableKey{}, unauthenticated("unknown key id", nil)
}

// refreshIfStale starts a background reload once the keys are older than
// KeyMaxAge. The request that notices goes on with the current keys, and a
// failed reload keeps them (retried at most once per RefetchInterval).
func (v *Verifier) refreshIfStale(ctx context.Context) {
	v.mu.RLock()
	stale := v.now().Sub(v.loadedAt) >= KeyMaxAge
	v.mu.RUnlock()
	if !stale || !v.refreshing.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer v.refreshing.Store(false)
		_ = v.refresh(ctx, false)
	}()
}

func (v *Verifier) isLoaded() bool {
	v.mu.RLock()
	defer v.mu.RUnlock()
	return v.loaded
}

func (v *Verifier) find(kid string) (usableKey, bool) {
	v.mu.RLock()
	defer v.mu.RUnlock()
	if kid == "" {
		if len(v.keys) == 1 {
			return v.keys[0], true
		}
		return usableKey{}, false
	}
	for _, k := range v.keys {
		if k.key.KeyID == kid {
			return k, true
		}
	}
	return usableKey{}, false
}

// refresh loads discovery and the JWKS. initial is true when there is no
// usable key yet: a failure then is ErrUpstream. Otherwise it is a
// rate-limited refetch (unknown kid or stale keys) and the old keys are kept
// on failure.
func (v *Verifier) refresh(ctx context.Context, initial bool) error {
	v.fetchMu.Lock()
	defer v.fetchMu.Unlock()
	now := v.now()

	if initial {
		if v.isLoaded() { // someone else loaded while we waited
			return nil
		}
		v.mu.RLock()
		failed := v.lastFailure
		v.mu.RUnlock()
		if !failed.IsZero() && now.Sub(failed) < initialBackoff {
			return &Error{Kind: ErrUpstream, Reason: "no signing keys (retry backoff)"}
		}
	} else {
		v.mu.RLock()
		last := v.lastRefetch
		v.mu.RUnlock()
		if !last.IsZero() && now.Sub(last) < RefetchInterval {
			return nil
		}
		v.mu.Lock()
		v.lastRefetch = now
		v.mu.Unlock()
	}

	// Detached from the request: the keys are shared, so one caller that
	// disconnects must not fail the fetch for everyone.
	keys, uri, err := v.fetch(context.WithoutCancel(ctx))
	v.mu.Lock()
	defer v.mu.Unlock()
	if err != nil {
		if initial {
			v.lastFailure = now
		}
		v.log.Warn("fetching signing keys failed", slog.String("error", err.Error()), slog.Bool("cached", v.loaded))
		if initial {
			return &Error{Kind: ErrUpstream, Reason: "no signing keys", Cause: err}
		}
		return err
	}
	if len(keys) == 0 {
		err := errors.New("JWKS has no usable signing keys")
		// Logged because the cached keys, which the IdP no longer publishes,
		// stay accepted.
		v.log.Warn("fetching signing keys failed", slog.String("error", err.Error()), slog.Bool("cached", v.loaded))
		if initial {
			v.lastFailure = now
			return &Error{Kind: ErrUpstream, Reason: "no signing keys", Cause: err}
		}
		return err // keep old keys
	}
	v.keys, v.loaded, v.jwksURI, v.loadedAt = keys, true, uri, now
	return nil
}

func (v *Verifier) fetch(ctx context.Context) ([]usableKey, string, error) {
	v.mu.RLock()
	uri := v.jwksURI
	v.mu.RUnlock()
	if uri == "" {
		var disc struct {
			Issuer  string `json:"issuer"`
			JWKSURI string `json:"jwks_uri"`
		}
		discURL := strings.TrimRight(v.cfg.OIDCIssuer, "/") + "/.well-known/openid-configuration"
		if err := v.getJSON(ctx, discURL, &disc); err != nil {
			return nil, "", fmt.Errorf("discovery: %w", err)
		}
		if strings.TrimRight(disc.Issuer, "/") != strings.TrimRight(v.cfg.OIDCIssuer, "/") {
			return nil, "", fmt.Errorf("discovery issuer %q does not match OIDC_ISSUER", disc.Issuer)
		}
		if disc.JWKSURI == "" {
			return nil, "", fmt.Errorf("discovery has no jwks_uri")
		}
		uri = disc.JWKSURI
	}
	var set jose.JSONWebKeySet
	if err := v.getJSON(ctx, uri, &set); err != nil {
		return nil, "", fmt.Errorf("jwks: %w", err)
	}
	var out []usableKey
	for _, k := range set.Keys {
		if uk, ok := usable(k); ok {
			out = append(out, uk)
		}
	}
	return out, uri, nil
}

// usable keeps only public signature keys with an asymmetric algorithm. A key
// without "alg" defaults to RS256 (RSA) or the curve's algorithm.
func usable(k jose.JSONWebKey) (usableKey, bool) {
	if k.Use != "sig" || !k.Valid() || !k.IsPublic() {
		return usableKey{}, false
	}
	alg := jose.SignatureAlgorithm(k.Algorithm)
	if alg == "" {
		alg = defaultAlg(k)
	}
	for _, a := range parseAlgs {
		if a == alg {
			return usableKey{key: k, alg: alg}, true
		}
	}
	return usableKey{}, false
}

func (v *Verifier) getJSON(ctx context.Context, url string, dst any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := v.client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("GET %s: status %d", url, resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, maxFetchBody)).Decode(dst)
}

func defaultAlg(k jose.JSONWebKey) jose.SignatureAlgorithm {
	switch pub := k.Key.(type) {
	case *ecdsa.PublicKey:
		switch pub.Curve.Params().BitSize {
		case 384:
			return jose.ES384
		case 521:
			return jose.ES512
		}
		return jose.ES256
	case ed25519.PublicKey:
		return jose.EdDSA
	default:
		return jose.RS256
	}
}
