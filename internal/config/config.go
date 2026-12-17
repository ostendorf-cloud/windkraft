// SPDX-License-Identifier: Elastic-2.0

// Package config reads the settings of the server from the environment.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"os"
	"strings"
)

// Prefix is the prefix of every environment variable of the server.
const Prefix = "WINDKRAFT_"

// Secret is a string that never shows itself in a log line or an error.
type Secret string

// String hides the value.
func (Secret) String() string { return "[redacted]" }

// GoString hides the value.
func (Secret) GoString() string { return "[redacted]" }

// LogValue hides the value in a structured log line.
func (Secret) LogValue() slog.Value { return slog.StringValue("[redacted]") }

// Reveal returns the value.
func (s Secret) Reveal() string { return string(s) }

// Config holds every setting of the server. It is read once at start.
type Config struct {
	// ListenAddr is the address of the API.
	ListenAddr string
	// MetricsAddr is the address of the metrics endpoint.
	MetricsAddr string
	// DatabaseURL is the connection string of PostgreSQL.
	DatabaseURL Secret
	// AllowedOrigins are the origins of the web app, for example https://app.example.com.
	AllowedOrigins []string
	// AllowedHosts are the host names the API answers to, with an optional port.
	AllowedHosts []string
	// LogLevel is the minimum level of the log.
	LogLevel slog.Level
}

// Lookup reads one environment variable. os.LookupEnv is the production value.
type Lookup func(name string) (string, bool)

// Load reads and validates the settings. It reports every problem at once.
func Load(lookup Lookup) (Config, error) {
	r := reader{lookup: lookup}

	cfg := Config{
		ListenAddr:  r.value("LISTEN_ADDR", ":8080"),
		MetricsAddr: r.value("METRICS_ADDR", ":9090"),
		DatabaseURL: Secret(r.secret("DATABASE_URL", "")),
	}

	if err := validateAddr(cfg.ListenAddr); err != nil {
		r.fail("LISTEN_ADDR", err)
	}
	if err := validateAddr(cfg.MetricsAddr); err != nil {
		r.fail("METRICS_ADDR", err)
	}
	if cfg.ListenAddr == cfg.MetricsAddr {
		r.fail("METRICS_ADDR", errors.New("must differ from LISTEN_ADDR"))
	}

	switch dsn := cfg.DatabaseURL.Reveal(); {
	case dsn == "":
		r.fail("DATABASE_URL", errors.New("is required"))
	case !strings.HasPrefix(dsn, "postgres://") && !strings.HasPrefix(dsn, "postgresql://"):
		r.fail("DATABASE_URL", errors.New("must start with postgres:// or postgresql://"))
	}

	origins, err := parseOrigins(splitList(r.value("ALLOWED_ORIGINS", "")))
	if err != nil {
		r.fail("ALLOWED_ORIGINS", err)
	}
	cfg.AllowedOrigins = origins

	hosts, err := parseHosts(splitList(r.value("ALLOWED_HOSTS", "")))
	if err != nil {
		r.fail("ALLOWED_HOSTS", err)
	}
	cfg.AllowedHosts = hosts

	if err := cfg.LogLevel.UnmarshalText([]byte(r.value("LOG_LEVEL", "info"))); err != nil {
		r.fail("LOG_LEVEL", errors.New("must be debug, info, warn or error"))
	}

	if err := errors.Join(r.errs...); err != nil {
		return Config{}, fmt.Errorf("invalid configuration: %w", err)
	}
	return cfg, nil
}

// ValidateServe checks the settings only the API needs.
func (c Config) ValidateServe() error {
	var errs []error
	if len(c.AllowedOrigins) == 0 {
		errs = append(errs, fmt.Errorf("%sALLOWED_ORIGINS: at least one origin is required", Prefix))
	}
	if len(c.AllowedHosts) == 0 {
		errs = append(errs, fmt.Errorf("%sALLOWED_HOSTS: at least one host is required", Prefix))
	}
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("invalid configuration: %w", err)
	}
	return nil
}

type reader struct {
	lookup Lookup
	errs   []error
}

func (r *reader) fail(name string, err error) {
	r.errs = append(r.errs, fmt.Errorf("%s%s: %w", Prefix, name, err))
}

func (r *reader) value(name, fallback string) string {
	if v, ok := r.lookup(Prefix + name); ok && v != "" {
		return strings.TrimSpace(v)
	}
	return fallback
}

// secret reads NAME or, when it is not set, the file named in NAME_FILE.
// Setting both is an error.
func (r *reader) secret(name, fallback string) string {
	direct, hasDirect := r.lookup(Prefix + name)
	path, hasFile := r.lookup(Prefix + name + "_FILE")
	switch {
	case hasDirect && direct != "" && hasFile && path != "":
		r.fail(name, fmt.Errorf("set either %s%s or %s%s_FILE, not both", Prefix, name, Prefix, name))
		return fallback
	case hasFile && path != "":
		data, err := os.ReadFile(path) //nolint:gosec // The path is operator configuration.
		if err != nil {
			r.fail(name+"_FILE", errors.New("cannot read the file"))
			return fallback
		}
		return strings.TrimSpace(string(data))
	case hasDirect && direct != "":
		return strings.TrimSpace(direct)
	}
	return fallback
}

func splitList(s string) []string {
	var out []string
	for part := range strings.SplitSeq(s, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

func validateAddr(addr string) error {
	if _, port, err := net.SplitHostPort(addr); err != nil || port == "" {
		return errors.New("must be host:port or :port")
	}
	return nil
}

func parseOrigins(list []string) ([]string, error) {
	out := make([]string, 0, len(list))
	for _, item := range list {
		u, err := url.Parse(item)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" ||
			(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
			return nil, fmt.Errorf("%q is not an origin like https://app.example.com", item)
		}
		out = append(out, strings.ToLower(u.Scheme+"://"+u.Host))
	}
	return out, nil
}

func parseHosts(list []string) ([]string, error) {
	out := make([]string, 0, len(list))
	for _, item := range list {
		if strings.ContainsAny(item, "/@?# ") || strings.Contains(item, "://") {
			return nil, fmt.Errorf("%q is not a host name with an optional port", item)
		}
		out = append(out, strings.ToLower(item))
	}
	return out, nil
}
