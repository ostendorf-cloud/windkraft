// SPDX-License-Identifier: Elastic-2.0

// Package static is the file server of the web app and of the documentation
// site. In the mode app it serves a single page app that was built to static
// files, sets the security headers and serves the runtime settings of the app as
// a generated file. In the mode site it serves a multi page static site.
package static

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// Prefix is the prefix of every environment variable of the file server.
const Prefix = "WINDKRAFT_APP_"

// The values of WINDKRAFT_APP_MODE.
const (
	ModeApp  = "app"
	ModeSite = "site"
)

// Config holds every setting of the file server. It is read once at start.
type Config struct {
	// ListenAddr is the address the server listens on.
	ListenAddr string
	// MetricsAddr is the address of the metrics endpoint.
	MetricsAddr string
	// Dir is the directory with the built app.
	Dir string
	// Site selects the mode site: a multi page static site with a page of its own
	// for every path. Unknown paths answer 404, a directory serves its index.html,
	// and the generated settings file is /site-config.json, not /config.json. The API
	// URL is optional in this mode.
	Site bool
	// APIURL is the public URL of the API, without a trailing slash. It may carry
	// a path prefix such as /api. It is required in the mode app.
	APIURL string
	// PublicURL is the public address of this site with its path, without a
	// trailing slash: https://example.com/app. The server serves the site below
	// this path and writes the origin and the path into the files it serves. It
	// defaults to http://localhost and the port of the listen address.
	PublicURL string
	// PublicOrigin and BasePath are the two parts of PublicURL. The base path is
	// empty for a site at the root of its host.
	PublicOrigin string
	BasePath     string
	// WebAppURL is the public address of the web app. The landing page uses it
	// to keep crawlers out of the app when both share one host. Empty means none.
	WebAppURL string
	// DocsURL is the address of the documentation site, without a trailing slash.
	// The app links to it. Empty means that no site is set.
	DocsURL string
	// RepositoryURL is the address of the source repository, for the landing page.
	// Empty means that the page keeps the address it was built with.
	RepositoryURL string
	// ImprintURL and PrivacyURL are the addresses of the imprint and of the
	// privacy policy, which the operator hosts elsewhere. Every image links them
	// when they are set and shows no link when they are empty.
	ImprintURL string
	PrivacyURL string
	// BehindTLSProxy tells the server that a proxy ends TLS in front of it, so
	// it sends Strict-Transport-Security on every answer.
	BehindTLSProxy bool
	// LogLevel is the minimum level of the log.
	LogLevel slog.Level
}

// Lookup reads one environment variable. os.LookupEnv is the production value.
type Lookup func(name string) (string, bool)

// Load reads and validates the settings. It reports every problem at once.
func Load(lookup Lookup) (Config, error) {
	r := reader{lookup: lookup}

	cfg := Config{
		ListenAddr: r.value("LISTEN_ADDR", ":3000"),
		Dir:        r.value("DIR", "/public"),
	}
	r.checkAddr("LISTEN_ADDR", cfg.ListenAddr)
	cfg.MetricsAddr = r.value("METRICS_LISTEN_ADDR", ":9091")
	r.checkAddr("METRICS_LISTEN_ADDR", cfg.MetricsAddr)
	if cfg.MetricsAddr == cfg.ListenAddr {
		r.fail("METRICS_LISTEN_ADDR", errors.New("must differ from LISTEN_ADDR"))
	}

	switch v := strings.ToLower(r.value("MODE", ModeApp)); v {
	case ModeApp:
	case ModeSite:
		cfg.Site = true
	default:
		r.fail("MODE", errors.New("must be app or site"))
	}

	if raw := r.value("API_URL", ""); raw == "" {
		if !cfg.Site {
			r.fail("API_URL", errors.New("is required"))
		}
	} else if api, err := ParsePublicURL(raw); err != nil {
		r.fail("API_URL", err)
	} else {
		cfg.APIURL = api
	}

	if raw := r.value("PUBLIC_URL", ""); raw != "" {
		if public, err := ParsePublicURL(raw); err != nil {
			r.fail("PUBLIC_URL", err)
		} else {
			cfg.PublicURL = public
		}
	}
	if cfg.PublicURL == "" {
		_, port, _ := net.SplitHostPort(cfg.ListenAddr)
		cfg.PublicURL = "http://localhost"
		if port != "" {
			cfg.PublicURL += ":" + port
		}
	}
	cfg.PublicOrigin, cfg.BasePath = splitPublicURL(cfg.PublicURL)

	if raw := r.value("WEBAPP_URL", ""); raw != "" {
		if web, err := ParsePublicURL(raw); err != nil {
			r.fail("WEBAPP_URL", err)
		} else {
			cfg.WebAppURL = web
		}
	}

	if raw := r.value("DOCS_URL", ""); raw != "" {
		if docs, err := ParsePublicURL(raw); err != nil {
			r.fail("DOCS_URL", err)
		} else {
			cfg.DocsURL = docs
		}
	}

	cfg.RepositoryURL = r.link("REPOSITORY_URL")
	cfg.ImprintURL = r.link("IMPRINT_URL")
	cfg.PrivacyURL = r.link("PRIVACY_URL")

	switch v := strings.ToLower(r.value("BEHIND_TLS_PROXY", "false")); v {
	case "true", "1":
		cfg.BehindTLSProxy = true
	case "false", "0":
	default:
		r.fail("BEHIND_TLS_PROXY", errors.New("must be true or false"))
	}

	if err := cfg.LogLevel.UnmarshalText([]byte(r.value("LOG_LEVEL", "info"))); err != nil {
		r.fail("LOG_LEVEL", errors.New("must be debug, info, warn or error"))
	}

	if err := errors.Join(r.errs...); err != nil {
		return Config{}, fmt.Errorf("invalid configuration: %w", err)
	}
	return cfg, nil
}

// LoadListenAddr reads the one setting the health check needs.
func LoadListenAddr(lookup Lookup) (string, error) {
	r := reader{lookup: lookup}
	addr := r.value("LISTEN_ADDR", ":3000")
	r.checkAddr("LISTEN_ADDR", addr)
	if err := errors.Join(r.errs...); err != nil {
		return "", fmt.Errorf("invalid configuration: %w", err)
	}
	return addr, nil
}

// ParseOrigin checks that s is an origin like https://api.example.com and
// returns it in its normal form. A trailing slash is accepted and dropped.
func ParseOrigin(s string) (string, error) {
	for _, c := range s {
		if c == '%' || c > unicode.MaxASCII {
			return "", fmt.Errorf("%q has a percent escape or a non-ASCII character: write the host in its ASCII (punycode) form", s)
		}
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" ||
		(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" || u.User != nil ||
		strings.ContainsAny(s, " \t\r\n;,'\"") {
		return "", fmt.Errorf("%q is not an origin like https://api.example.com", s)
	}
	return strings.ToLower(u.Scheme + "://" + u.Host), nil
}

// ParsePublicURL checks that s is an http or https address with an optional
// path of plain segments, no query and no fragment. It returns it in its normal
// form, without a trailing slash.
func ParsePublicURL(s string) (string, error) {
	for _, c := range s {
		if c == '%' || c > unicode.MaxASCII {
			return "", fmt.Errorf("%q has a percent escape or a non-ASCII character: write the host in its ASCII (punycode) form", s)
		}
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" ||
		u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.User != nil || strings.ContainsAny(s, " \t\r\n;,'\"\\<>&`${}") ||
		looksLikeAPlaceholder(s) {
		return "", fmt.Errorf("%q is not an address like https://example.com or https://example.com/app", s)
	}
	// The same path rule as WINDKRAFT_WEB_PATH of the API (webPathPattern in internal/config): plain
	// segments that do not start with a dot, so the two servers agree on what a path is.
	if trimmed := strings.TrimRight(u.Path, "/"); trimmed != "" && !pathPattern.MatchString(trimmed) {
		return "", fmt.Errorf("%q has a path that is not made of plain segments: use letters, digits, dot, dash, underscore and tilde, and start every segment with a letter or a digit", s)
	}
	u.Scheme = strings.ToLower(u.Scheme)
	u.Host = strings.ToLower(u.Host)
	return strings.TrimRight(u.String(), "/"), nil
}

// looksLikeAPlaceholder reports whether an address holds the marker of the placeholders of a build.
// The server refuses to start when a placeholder is left in a file, so a value with the marker
// would stop it.
func looksLikeAPlaceholder(s string) bool {
	return strings.Contains(strings.ToLower(s), tokenMarker)
}

// pathPattern is the path of a public address: plain segments. It is the pattern of
// WINDKRAFT_WEB_PATH of the API.
var pathPattern = regexp.MustCompile(`^(/[A-Za-z0-9][A-Za-z0-9._~-]*)+$`)

// splitPublicURL cuts a normalised public URL into its origin and its path.
func splitPublicURL(public string) (origin, basePath string) {
	u, err := url.Parse(public)
	if err != nil {
		return public, ""
	}
	return u.Scheme + "://" + u.Host, u.Path
}

// ParseDocsURL checks that s is an http or https URL without user, query or
// fragment, and returns it without a trailing slash. A path is allowed.
func ParseDocsURL(s string) (string, error) {
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" ||
		u.RawQuery != "" || u.Fragment != "" || u.User != nil || strings.ContainsAny(s, " \t\r\n;,'\"") {
		return "", fmt.Errorf("%q is not an address like https://docs.example.com", s)
	}
	u.Scheme = strings.ToLower(u.Scheme)
	u.Host = strings.ToLower(u.Host)
	return strings.TrimRight(u.String(), "/"), nil
}

// ParseLinkURL checks that s is an absolute http or https URL without user or
// fragment, and returns it as it is. A path and a query are allowed. It is for
// a link that the operator sets and the page shows.
func ParseLinkURL(s string) (string, error) {
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" ||
		u.Fragment != "" || u.User != nil || strings.ContainsAny(s, " \t\r\n;,'\"<>&\\`${}") ||
		looksLikeAPlaceholder(s) {
		return "", fmt.Errorf("%q is not an address like https://example.com/imprint", s)
	}
	u.Scheme = strings.ToLower(u.Scheme)
	u.Host = strings.ToLower(u.Host)
	return u.String(), nil
}

type reader struct {
	lookup Lookup
	errs   []error
}

func (r *reader) fail(name string, err error) {
	r.errs = append(r.errs, fmt.Errorf("%s%s: %w", Prefix, name, err))
}

// link reads an optional address of a link. An empty variable gives an empty value.
func (r *reader) link(name string) string {
	raw := r.value(name, "")
	if raw == "" {
		return ""
	}
	parsed, err := ParseLinkURL(raw)
	if err != nil {
		r.fail(name, err)
		return ""
	}
	return parsed
}

func (r *reader) checkAddr(name, addr string) {
	if _, port, err := net.SplitHostPort(addr); err != nil {
		r.fail(name, errors.New("must be host:port or :port"))
	} else if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		r.fail(name, errors.New("must have a port between 1 and 65535"))
	}
}

// value returns the trimmed variable, or the fallback when it is empty.
func (r *reader) value(name, fallback string) string {
	if v, ok := r.lookup(Prefix + name); ok {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return fallback
}
