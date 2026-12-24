// Package httpx holds the HTTP conventions shared by every handler: the error
// envelope, route matching and the middleware chain.
package httpx

import (
	"encoding/json"
	"net/http"
)

// FieldError is one entry of details.fields.
type FieldError struct {
	Field   string `json:"field"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Common field error codes shared by every service.
const (
	FieldRequired              = "required"
	FieldInvalid               = "invalid"
	FieldTooLong               = "too_long"
	FieldTooShort              = "too_short"
	FieldOutOfRange            = "out_of_range"
	FieldSurroundingWhitespace = "surrounding_whitespace"
	FieldNotFound              = "not_found"
	FieldDuplicate             = "duplicate"
	FieldUnknown               = "unknown_field"
	// FieldUnsupportedCharacter is specific to this service: the bundled font
	// has no glyph for a character of the value.
	FieldUnsupportedCharacter = "unsupported_character"
)

// APIError is an error that maps to the standard error envelope.
type APIError struct {
	Status  int
	Code    string
	Message string
	Details map[string]any
	// Header holds extra response headers (for example Allow on a 405).
	Header http.Header
}

func (e *APIError) Error() string { return e.Code + ": " + e.Message }

// WithDetails returns a copy of e with a details entry added.
func (e *APIError) WithDetails(key string, value any) *APIError {
	c := *e
	c.Details = map[string]any{}
	for k, v := range e.Details {
		c.Details[k] = v
	}
	c.Details[key] = value
	return &c
}

// NewError builds an APIError for a code that has no dedicated helper
// (business error codes such as render_timeout).
func NewError(status int, code, message string) *APIError {
	return &APIError{Status: status, Code: code, Message: message}
}

// InvalidRequest is a 400 invalid_request; fields may be empty.
func InvalidRequest(message string, fields ...FieldError) *APIError {
	e := NewError(http.StatusBadRequest, "invalid_request", message)
	if len(fields) > 0 {
		e.Details = map[string]any{"fields": fields}
	}
	return e
}

// InvalidField is a 400 invalid_request with a single field error.
func InvalidField(field, code, message string) *APIError {
	return InvalidRequest("Invalid request.", FieldError{Field: field, Code: code, Message: message})
}

func Unauthenticated(message string) *APIError {
	return NewError(http.StatusUnauthorized, "unauthenticated", message)
}
func MissingRole() *APIError {
	return NewError(http.StatusForbidden, "missing_role", "The caller does not have a role that allows using this service.")
}
func NotFound(message string) *APIError { return NewError(http.StatusNotFound, "not_found", message) }
func MethodNotAllowed(allow string) *APIError {
	e := NewError(http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed.")
	if allow != "" {
		e.Header = http.Header{"Allow": {allow}}
	}
	return e
}

// RendererBusy: no compile slot became free in time.
func RendererBusy() *APIError {
	return NewError(http.StatusServiceUnavailable, "renderer_busy", "All render slots are in use; try again later.")
}

// RenderTimeout: the document did not compile in time.
func RenderTimeout() *APIError {
	return NewError(http.StatusGatewayTimeout, "render_timeout", "Rendering the document took too long.")
}
func PayloadTooLarge(limit int64) *APIError {
	return NewError(http.StatusRequestEntityTooLarge, "payload_too_large", "Request body is too large.").
		WithDetails("maxBytes", limit)
}
func Internal() *APIError {
	return NewError(http.StatusInternalServerError, "internal_error", "Internal server error.")
}
func UpstreamUnavailable(message string) *APIError {
	return NewError(http.StatusServiceUnavailable, "upstream_unavailable", message)
}

type envelope struct {
	Error envelopeBody `json:"error"`
}

type envelopeBody struct {
	Code    string         `json:"code"`
	Message string         `json:"message"`
	Details map[string]any `json:"details"`
}

// WriteError writes e as the standard error envelope.
func WriteError(w http.ResponseWriter, e *APIError) {
	for k, v := range e.Header {
		w.Header()[k] = v
	}
	details := e.Details
	if details == nil {
		details = map[string]any{}
	}
	body := envelope{Error: envelopeBody{Code: e.Code, Message: e.Message, Details: details}}
	WriteJSON(w, e.Status, body)
}

// WriteJSON writes v as JSON with the given status.
func WriteJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
