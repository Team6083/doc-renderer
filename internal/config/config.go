// Package config parses and validates the environment-variable configuration
// described in docs/configuration.md.
package config

import (
	"fmt"
	"log/slog"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Config is the validated, effective configuration.
type Config struct {
	ListenAddr        string
	MetricsListenAddr string // "off" disables the ops server
	LogLevel          slog.Level
	logLevelName      string
	ShutdownTimeout   time.Duration

	OIDCIssuer    string
	OIDCAudience  string
	OIDCClockSkew time.Duration

	// AllowedRoles is nil when ALLOWED_ROLES is unset (no restriction).
	AllowedRoles *RoleList

	// TemplatesDir is the template root directory (read once at startup).
	TemplatesDir string
	// RenderTimeout bounds waiting for a compile slot plus compiling.
	RenderTimeout     time.Duration
	RenderConcurrency int
}

// MetricsEnabled reports whether the ops server should run.
func (c *Config) MetricsEnabled() bool { return c.MetricsListenAddr != "off" }

// Error carries every configuration problem found at startup.
type Error struct {
	Problems []string
}

func (e *Error) Error() string {
	return "invalid configuration:\n  - " + strings.Join(e.Problems, "\n  - ")
}

// Load reads the configuration through getenv (usually os.Getenv). An empty
// value counts as unset. All problems are collected and returned together as
// an *Error.
func Load(getenv func(string) string) (*Config, error) {
	l := &loader{getenv: getenv}
	c := &Config{}

	c.ListenAddr = l.str("LISTEN_ADDR", ":8080")
	c.MetricsListenAddr = l.str("METRICS_LISTEN_ADDR", ":9090")
	c.logLevelName = l.str("LOG_LEVEL", "info")
	switch c.logLevelName {
	case "debug":
		c.LogLevel = slog.LevelDebug
	case "info":
		c.LogLevel = slog.LevelInfo
	case "warn":
		c.LogLevel = slog.LevelWarn
	case "error":
		c.LogLevel = slog.LevelError
	default:
		l.fail("LOG_LEVEL must be one of debug, info, warn, error (got %q)", c.logLevelName)
	}
	c.ShutdownTimeout = l.duration("SHUTDOWN_TIMEOUT", 30*time.Second, true)

	c.OIDCIssuer = l.required("OIDC_ISSUER")
	if c.OIDCIssuer != "" {
		if u, err := url.Parse(c.OIDCIssuer); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
			l.fail("OIDC_ISSUER must be an http(s) URL without credentials")
		}
	}
	c.OIDCAudience = l.required("OIDC_AUDIENCE")
	c.OIDCClockSkew = l.duration("OIDC_CLOCK_SKEW", 60*time.Second, false)

	if v := l.str("ALLOWED_ROLES", ""); v != "" {
		rl, err := ParseRoleList(v)
		if err != nil {
			l.fail("ALLOWED_ROLES: %v", err)
		} else if rl.Empty() {
			l.fail("ALLOWED_ROLES must list at least one role, or be unset for no restriction")
		}
		c.AllowedRoles = &rl
	}
	c.TemplatesDir = l.required("TEMPLATES_DIR")
	c.RenderTimeout = l.duration("RENDER_TIMEOUT", 4*time.Second, true)
	c.RenderConcurrency = l.positiveInt("RENDER_CONCURRENCY", 2)

	if len(l.problems) > 0 {
		return nil, &Error{Problems: l.problems}
	}
	return c, nil
}

// Attrs returns the effective configuration as log attributes. The service has
// no secrets of its own.
func (c *Config) Attrs() []slog.Attr {
	roles := func(r *RoleList) string {
		if r == nil {
			return "unrestricted"
		}
		return r.String()
	}
	return []slog.Attr{
		slog.String("LISTEN_ADDR", c.ListenAddr),
		slog.String("METRICS_LISTEN_ADDR", c.MetricsListenAddr),
		slog.String("LOG_LEVEL", c.logLevelName),
		slog.String("SHUTDOWN_TIMEOUT", c.ShutdownTimeout.String()),
		slog.String("OIDC_ISSUER", c.OIDCIssuer),
		slog.String("OIDC_AUDIENCE", c.OIDCAudience),
		slog.String("OIDC_CLOCK_SKEW", c.OIDCClockSkew.String()),
		slog.String("ALLOWED_ROLES", roles(c.AllowedRoles)),
		slog.String("TEMPLATES_DIR", c.TemplatesDir),
		slog.String("RENDER_TIMEOUT", c.RenderTimeout.String()),
		slog.Int("RENDER_CONCURRENCY", c.RenderConcurrency),
	}
}

type loader struct {
	getenv   func(string) string
	problems []string
}

func (l *loader) fail(format string, args ...any) {
	l.problems = append(l.problems, fmt.Sprintf(format, args...))
}

func (l *loader) str(name, def string) string {
	if v := strings.TrimSpace(l.getenv(name)); v != "" {
		return v
	}
	return def
}

func (l *loader) required(name string) string {
	v := l.str(name, "")
	if v == "" {
		l.fail("%s is required", name)
	}
	return v
}

func (l *loader) positiveInt(name string, def int) int {
	v := l.str(name, "")
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 {
		l.fail("%s must be a positive integer (got %q)", name, v)
		return def
	}
	return n
}

func (l *loader) duration(name string, def time.Duration, positive bool) time.Duration {
	v := l.str(name, "")
	if v == "" {
		return def
	}
	d, err := ParseDuration(v)
	if err != nil {
		l.fail("%s: %v", name, err)
		return def
	}
	if d < 0 || (positive && d == 0) {
		l.fail("%s must be %s (got %q)", name, map[bool]string{true: "positive", false: "not negative"}[positive], v)
		return def
	}
	return d
}

var daysRe = regexp.MustCompile(`(\d+(?:\.\d+)?)d`)

// ParseDuration is time.ParseDuration plus a "d" (24 hours) unit, so "90d" and
// "1d12h" are accepted.
func ParseDuration(s string) (time.Duration, error) {
	var perr error
	conv := daysRe.ReplaceAllStringFunc(s, func(m string) string {
		f, err := strconv.ParseFloat(strings.TrimSuffix(m, "d"), 64)
		if err != nil {
			perr = err
			return m
		}
		return strconv.FormatFloat(f*24, 'f', -1, 64) + "h"
	})
	if perr != nil {
		return 0, fmt.Errorf("invalid duration %q", s)
	}
	d, err := time.ParseDuration(conv)
	if err != nil {
		return 0, fmt.Errorf("invalid duration %q (use Go syntax such as 30s, 5m, or 90d)", s)
	}
	return d, nil
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
