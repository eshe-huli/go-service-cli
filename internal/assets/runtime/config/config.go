// Package config reads the service's platform settings from the environment and
// validates all of them at boot (EDGE): the service refuses to start while any
// setting is missing or wrong, and names each one. Module settings use the same
// Reader from their own composition code, so one boot reports every problem.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Env is where the service runs.
type Env string

const (
	Development Env = "development"
	Staging     Env = "staging"
	Production  Env = "production"
)

// AuthMode is how callers are verified.
type AuthMode string

const (
	// AuthOIDC verifies bearer tokens against an OpenID Connect issuer. The
	// verifier comes from the platform.oidc-auth capability.
	AuthOIDC AuthMode = "oidc"
	// AuthLocal treats every request as one local developer. Development only,
	// on a loopback address only.
	AuthLocal AuthMode = "local"
)

// PermissionsSource is what decides endpoint permissions.
type PermissionsSource string

const (
	// PermissionsDeny refuses every protected endpoint until roles are enabled.
	PermissionsDeny PermissionsSource = "deny"
	// PermissionsRoles grants by the caller's roles and the reviewed role table in bootstrap.
	PermissionsRoles PermissionsSource = "roles"
)

// Config is every platform setting of the service.
type Config struct {
	Env             Env
	LogLevel        slog.Level
	HTTP            HTTP
	Auth            Auth
	ShutdownTimeout time.Duration
}

// HTTP configures the server.
type HTTP struct {
	Addr              string
	ReadHeaderTimeout time.Duration
	ReadTimeout       time.Duration
	WriteTimeout      time.Duration
	IdleTimeout       time.Duration
}

// Auth configures authentication and permissions.
type Auth struct {
	Mode           AuthMode
	OIDCIssuer     string
	OIDCAudience   string
	RolesClaim     string
	LocalPrincipal string
	LocalRoles     []string
	Permissions    PermissionsSource
}

// Load reads the process environment.
func Load() (Config, error) { return Read(os.LookupEnv) }

// Read reads settings through lookup, such as os.LookupEnv.
func Read(lookup func(string) (string, bool)) (Config, error) {
	r := NewReader(lookup)
	c := Config{
		Env:      Env(r.OneOf("APP_ENV", "", "development", "staging", "production")),
		LogLevel: r.Level("LOG_LEVEL", slog.LevelInfo),
		HTTP: HTTP{
			Addr:              r.Text("HTTP_ADDR", "127.0.0.1:8080"),
			ReadHeaderTimeout: r.Duration("HTTP_READ_HEADER_TIMEOUT", 5*time.Second),
			ReadTimeout:       r.Duration("HTTP_READ_TIMEOUT", 15*time.Second),
			WriteTimeout:      r.Duration("HTTP_WRITE_TIMEOUT", 30*time.Second),
			IdleTimeout:       r.Duration("HTTP_IDLE_TIMEOUT", 60*time.Second),
		},
		Auth: Auth{
			Mode:           AuthMode(r.OneOf("AUTH_MODE", "", "oidc", "local")),
			OIDCIssuer:     r.Optional("OIDC_ISSUER"),
			OIDCAudience:   r.Optional("OIDC_AUDIENCE"),
			RolesClaim:     r.Text("OIDC_ROLES_CLAIM", "roles"),
			LocalPrincipal: r.Text("LOCAL_PRINCIPAL", "local-developer"),
			LocalRoles:     r.List("LOCAL_ROLES"),
			Permissions:    PermissionsSource(r.OneOf("PERMISSIONS", "deny", "deny", "roles")),
		},
		ShutdownTimeout: r.Duration("SHUTDOWN_TIMEOUT", 20*time.Second),
	}
	c.check(r)
	return c, r.Err()
}

// check validates settings that depend on each other.
func (c Config) check(r *Reader) {
	if _, _, err := net.SplitHostPort(c.HTTP.Addr); err != nil {
		r.Problem("HTTP_ADDR", "must be host:port, such as 127.0.0.1:8080")
	}
	switch c.Auth.Mode {
	case AuthLocal:
		if c.Env != Development {
			r.Problem("AUTH_MODE", "local is allowed only with APP_ENV=development")
		}
		if !Loopback(c.HTTP.Addr) {
			r.Problem("AUTH_MODE", "local is allowed only when HTTP_ADDR listens on a loopback address, such as 127.0.0.1:8080")
		}
	case AuthOIDC:
		u, err := url.Parse(c.Auth.OIDCIssuer)
		if c.Auth.OIDCIssuer == "" || err != nil || u.Host == "" || (u.Scheme != "https" && !(c.Env == Development && u.Scheme == "http")) {
			r.Problem("OIDC_ISSUER", "must be the issuer's https URL")
		}
		if c.Auth.OIDCAudience == "" {
			r.Problem("OIDC_AUDIENCE", "must name this service's audience (client or project ID)")
		}
	}
}

// Loopback reports whether addr listens only on this machine.
func Loopback(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// Reader collects every problem before failing, so one boot names them all.
type Reader struct {
	lookup   func(string) (string, bool)
	problems []string
}

// NewReader reads settings through lookup, such as os.LookupEnv.
func NewReader(lookup func(string) (string, bool)) *Reader { return &Reader{lookup: lookup} }

// Problem records that a setting is wrong; the message names what it must be.
func (r *Reader) Problem(name, msg string) { r.problems = append(r.problems, name+" "+msg) }

// Err is every recorded problem, or nil.
func (r *Reader) Err() error {
	if len(r.problems) == 0 {
		return nil
	}
	return errors.New("settings are not valid:\n  " + strings.Join(r.problems, "\n  "))
}

// Text is the setting, or def when unset; an empty def makes it required.
func (r *Reader) Text(name, def string) string {
	v, ok := r.lookup(name)
	v = strings.TrimSpace(v)
	if !ok || v == "" {
		if def == "" {
			r.Problem(name, "is required")
		}
		return def
	}
	return v
}

// Optional is the setting, or "" when unset.
func (r *Reader) Optional(name string) string {
	v, _ := r.lookup(name)
	return strings.TrimSpace(v)
}

// Secret is a required setting whose value is never echoed in a problem.
func (r *Reader) Secret(name string) string {
	v, ok := r.lookup(name)
	if !ok || strings.TrimSpace(v) == "" {
		r.Problem(name, "is required")
		return ""
	}
	return v
}

// OneOf is the setting, which must be one of allowed; an empty def makes it required.
func (r *Reader) OneOf(name, def string, allowed ...string) string {
	v := r.Text(name, def)
	if v != "" && !slices.Contains(allowed, v) {
		r.Problem(name, "must be one of: "+strings.Join(allowed, ", "))
	}
	return v
}

// List is a comma-separated setting without empty items.
func (r *Reader) List(name string) []string {
	v, _ := r.lookup(name)
	var out []string
	for _, s := range strings.Split(v, ",") {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// URL is an absolute http(s) URL; an empty def makes it required.
func (r *Reader) URL(name, def string) string {
	v := r.Text(name, def)
	if v == "" {
		return v
	}
	u, err := url.Parse(v)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		r.Problem(name, "must be an absolute http or https URL")
	}
	return v
}

// Bool is true or false, or def when unset.
func (r *Reader) Bool(name string, def bool) bool {
	v, ok := r.lookup(name)
	if !ok || strings.TrimSpace(v) == "" {
		return def
	}
	b, err := strconv.ParseBool(strings.TrimSpace(v))
	if err != nil {
		r.Problem(name, "must be true or false")
		return def
	}
	return b
}

// Duration is a positive duration such as 10s, or def when unset.
func (r *Reader) Duration(name string, def time.Duration) time.Duration {
	v, ok := r.lookup(name)
	if !ok || strings.TrimSpace(v) == "" {
		return def
	}
	d, err := time.ParseDuration(strings.TrimSpace(v))
	if err != nil || d <= 0 {
		r.Problem(name, "must be a positive duration, such as 10s")
		return def
	}
	return d
}

// Integer is a whole number from min to max, or def when unset.
func (r *Reader) Integer(name string, def, min, max int) int {
	v, ok := r.lookup(name)
	if !ok || strings.TrimSpace(v) == "" {
		return def
	}
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil || n < min || n > max {
		r.Problem(name, fmt.Sprintf("must be a whole number from %d to %d", min, max))
		return def
	}
	return n
}

// Level is a log level, or def when unset.
func (r *Reader) Level(name string, def slog.Level) slog.Level {
	v, ok := r.lookup(name)
	if !ok || strings.TrimSpace(v) == "" {
		return def
	}
	var l slog.Level
	if err := l.UnmarshalText([]byte(strings.TrimSpace(v))); err != nil {
		r.Problem(name, "must be debug, info, warn or error")
		return def
	}
	return l
}
