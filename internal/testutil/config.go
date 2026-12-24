package testutil

import (
	"testing"

	"github.com/team6083/doc-renderer/internal/config"
)

// Audience is the audience used by test tokens and the test configuration.
const Audience = "doc-renderer-api"

// Config builds a valid configuration through config.Load, so the test
// configuration goes through the same validation as production. Overrides are
// environment-variable names and values and replace the defaults; an empty
// value removes a default.
func Config(tb testing.TB, issuerURL string, overrides map[string]string) *config.Config {
	tb.Helper()
	env := map[string]string{
		"OIDC_ISSUER":   issuerURL,
		"OIDC_AUDIENCE": Audience,
		"ALLOWED_ROLES": Audience + ":render",
		"TEMPLATES_DIR": ExampleTemplates(),
	}
	for k, v := range overrides {
		env[k] = v
	}
	cfg, err := config.Load(func(k string) string { return env[k] })
	if err != nil {
		tb.Fatalf("test config: %v", err)
	}
	return cfg
}
