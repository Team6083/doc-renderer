package auth

import (
	"errors"
	"net/http"
	"strings"

	"github.com/team6083/doc-renderer/internal/httpx"
)

// Sentinel kinds. Every error returned by this package's authentication path
// is an *Error that matches exactly one of them with errors.Is.
var (
	// ErrUnauthenticated: the token is missing, malformed or fails a check (401).
	ErrUnauthenticated = errors.New("unauthenticated")
	// ErrMissingRole: the token is valid but the caller has none of
	// ALLOWED_ROLES (403 missing_role).
	ErrMissingRole = errors.New("missing role")
	// ErrUpstream: the identity provider cannot be reached and no signing keys
	// are cached (503 upstream_unavailable).
	ErrUpstream = errors.New("identity provider unavailable")
)

// Error is a typed authentication failure. Reason is for logs only and is
// never sent to the client.
type Error struct {
	Kind   error
	Reason string
	Cause  error
}

func (e *Error) Error() string {
	s := e.Kind.Error()
	if e.Reason != "" {
		s += ": " + e.Reason
	}
	if e.Cause != nil {
		s += ": " + e.Cause.Error()
	}
	return s
}

// Unwrap lets errors.Is match both the kind and the underlying cause.
func (e *Error) Unwrap() []error {
	if e.Cause != nil {
		return []error{e.Kind, e.Cause}
	}
	return []error{e.Kind}
}

// APIError maps the failure to the standard error envelope.
func (e *Error) APIError() *httpx.APIError {
	switch {
	case errors.Is(e.Kind, ErrMissingRole):
		return httpx.MissingRole()
	case errors.Is(e.Kind, ErrUpstream):
		return httpx.UpstreamUnavailable("The identity provider is temporarily unavailable.")
	default:
		return httpx.Unauthenticated("The access token is missing or invalid.")
	}
}

// AsAPIError converts any error from this package's authentication path into
// an API error; unknown errors become 500 internal_error.
func AsAPIError(err error) *httpx.APIError {
	var e *Error
	if errors.As(err, &e) {
		return e.APIError()
	}
	return httpx.Internal()
}

func unauthenticated(reason string, cause error) *Error {
	return &Error{Kind: ErrUnauthenticated, Reason: reason, Cause: cause}
}

// Authenticate verifies the bearer token of r. A request without a token is
// unauthenticated.
func (v *Verifier) Authenticate(r *http.Request) (*Principal, error) {
	scheme, token, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	token = strings.TrimSpace(token)
	if !strings.EqualFold(scheme, "Bearer") || token == "" {
		return nil, unauthenticated("no bearer token", nil)
	}
	return v.Verify(r.Context(), token)
}
