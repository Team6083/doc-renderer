package config_test

import (
	"errors"
	"testing"
	"time"

	"github.com/team6083/doc-renderer/internal/config"
)

func load(env map[string]string) (*config.Config, error) {
	return config.Load(func(k string) string { return env[k] })
}

func valid(extra map[string]string) map[string]string {
	env := map[string]string{
		"OIDC_ISSUER":   "https://idp.example.test/realms/x",
		"OIDC_AUDIENCE": "doc-renderer-api",
		"TEMPLATES_DIR": "/templates",
	}
	for k, v := range extra {
		env[k] = v
	}
	return env
}

func TestDefaults(t *testing.T) {
	c, err := load(valid(nil))
	if err != nil {
		t.Fatal(err)
	}
	if c.ListenAddr != ":8080" || c.MetricsListenAddr != ":9090" || !c.MetricsEnabled() ||
		c.ShutdownTimeout != 30*time.Second || c.OIDCClockSkew != time.Minute ||
		c.RenderTimeout != 4*time.Second || c.RenderConcurrency != 2 || c.AllowedRoles != nil {
		t.Fatalf("unexpected defaults: %+v", c)
	}
	for _, a := range c.Attrs() {
		if a.Key == "ALLOWED_ROLES" && a.Value.String() != "unrestricted" {
			t.Errorf("ALLOWED_ROLES logged as %q", a.Value)
		}
	}
}

func TestOverrides(t *testing.T) {
	c, err := load(valid(map[string]string{
		"METRICS_LISTEN_ADDR": "off", "RENDER_TIMEOUT": "1500ms", "RENDER_CONCURRENCY": "8",
		"ALLOWED_ROLES": " doc-renderer-api:render , ops", "SHUTDOWN_TIMEOUT": "1d",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if c.MetricsEnabled() || c.RenderTimeout != 1500*time.Millisecond || c.RenderConcurrency != 8 || c.ShutdownTimeout != 24*time.Hour {
		t.Fatalf("%+v", c)
	}
	if got := c.AllowedRoles.String(); got != "ops,doc-renderer-api:render" {
		t.Fatalf("roles = %q", got)
	}
}

func TestAllProblemsAreReported(t *testing.T) {
	_, err := load(map[string]string{
		"OIDC_ISSUER": "ftp://x", "LOG_LEVEL": "trace", "RENDER_TIMEOUT": "0s",
		"RENDER_CONCURRENCY": "two", "ALLOWED_ROLES": ":render", "SHUTDOWN_TIMEOUT": "soon",
	})
	var ce *config.Error
	if !errors.As(err, &ce) {
		t.Fatalf("err = %v", err)
	}
	// Six bad values plus the missing OIDC_AUDIENCE and TEMPLATES_DIR.
	if len(ce.Problems) != 8 {
		t.Fatalf("problems = %q", ce.Problems)
	}
}

func TestAllowedRolesNeverSilentlyEmpty(t *testing.T) {
	if _, err := load(valid(map[string]string{"ALLOWED_ROLES": ","})); err == nil {
		t.Fatal("a role list without entries was accepted")
	}
}
