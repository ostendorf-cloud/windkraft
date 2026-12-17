// SPDX-License-Identifier: Elastic-2.0

package config

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Defaults of the sign-in.
const (
	DefaultSessionLifetime    = 30 * 24 * time.Hour
	DefaultSessionIdleTimeout = 7 * 24 * time.Hour

	defaultGitHubAuthorizeURL = "https://github.com/login/oauth/authorize"
	defaultGitHubTokenURL     = "https://github.com/login/oauth/access_token" //nolint:gosec // A public URL, not a credential.
	defaultGitHubUserURL      = "https://api.github.com/user"

	// maxSessionLifetime bounds both durations of a session.
	maxSessionLifetime = 365 * 24 * time.Hour
)

// Auth holds the settings of the sign-in with GitHub.
type Auth struct {
	// GitHubClientID is the client ID of the GitHub OAuth App.
	GitHubClientID string
	// GitHubClientSecret is the client secret of the GitHub OAuth App.
	GitHubClientSecret Secret
	// AllowedLogins are the GitHub logins that may sign in, in lower case.
	AllowedLogins []string
	// PublicURL is the public base URL of the API without a trailing slash.
	PublicURL string
	// SessionLifetime is the absolute lifetime of a session.
	SessionLifetime time.Duration
	// SessionIdleTimeout ends a session that was not used for this long.
	SessionIdleTimeout time.Duration
	// GitHubAuthorizeURL, GitHubTokenURL and GitHubUserURL are the endpoints
	// of GitHub. A stand-in may replace them.
	GitHubAuthorizeURL string
	GitHubTokenURL     string
	GitHubUserURL      string
	// InsecureCookies turns the cookie prefix and the Secure flag off, and
	// allows plain http endpoints for GitHub. It is only accepted when every
	// origin and the public URL of the API are loopback addresses.
	InsecureCookies bool
	// ClientIPHeader names a header a trusted proxy sets to the address of the
	// client. Empty means the address of the connection.
	ClientIPHeader string
}

// SessionCookieName is the name of the session cookie.
func (a Auth) SessionCookieName() string { return a.cookiePrefix() + "session" }

// LoginCookieName is the name of the cookie that binds a sign-in to its browser.
func (a Auth) LoginCookieName() string { return a.cookiePrefix() + "login" }

func (a Auth) cookiePrefix() string {
	if a.InsecureCookies {
		return ""
	}
	return "__Host-"
}

// CallbackURL is the redirect URL registered at GitHub.
func (a Auth) CallbackURL() string { return a.PublicURL + "/api/v1/auth/github/callback" }

var (
	loginPattern    = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})$`)
	clientIDPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)
)

func loadAuth(r *reader) Auth {
	a := Auth{
		GitHubClientID:     r.value("GITHUB_CLIENT_ID", ""),
		GitHubClientSecret: Secret(r.secret("GITHUB_CLIENT_SECRET", "")),
		GitHubAuthorizeURL: r.value("GITHUB_AUTHORIZE_URL", defaultGitHubAuthorizeURL),
		GitHubTokenURL:     r.value("GITHUB_TOKEN_URL", defaultGitHubTokenURL),
		GitHubUserURL:      r.value("GITHUB_USER_URL", defaultGitHubUserURL),
		ClientIPHeader:     http.CanonicalHeaderKey(r.value("CLIENT_IP_HEADER", "")),
	}
	if a.GitHubClientID != "" && !clientIDPattern.MatchString(a.GitHubClientID) {
		r.fail("GITHUB_CLIENT_ID", errors.New("is not a valid client ID"))
	}
	if a.ClientIPHeader != "" && !validHeaderName(a.ClientIPHeader) {
		r.fail("CLIENT_IP_HEADER", errors.New("is not a valid header name"))
	}

	insecure, err := parseBool(r.value("INSECURE_COOKIES", "false"))
	if err != nil {
		r.fail("INSECURE_COOKIES", err)
	}
	a.InsecureCookies = insecure

	seen := map[string]bool{}
	for _, login := range splitList(r.value("ALLOWED_LOGINS", "")) {
		if !loginPattern.MatchString(login) {
			r.fail("ALLOWED_LOGINS", fmt.Errorf("%q is not a GitHub login", login))
			continue
		}
		login = strings.ToLower(login)
		if !seen[login] {
			seen[login] = true
			a.AllowedLogins = append(a.AllowedLogins, login)
		}
	}

	if raw := r.value("PUBLIC_API_URL", ""); raw != "" {
		pub, err := parseBaseURL(raw)
		if err != nil {
			r.fail("PUBLIC_API_URL", err)
		}
		a.PublicURL = pub
	}

	a.SessionLifetime = r.duration("SESSION_LIFETIME", DefaultSessionLifetime)
	a.SessionIdleTimeout = r.duration("SESSION_IDLE_TIMEOUT", DefaultSessionIdleTimeout)
	if a.SessionIdleTimeout > a.SessionLifetime {
		r.fail("SESSION_IDLE_TIMEOUT", errors.New("must not be longer than SESSION_LIFETIME"))
	}
	return a
}

// check validates what needs more than one setting. origins are the allowed
// origins of the web app.
func (a Auth) check(r *reader, origins []string) {
	for name, raw := range map[string]string{
		"GITHUB_AUTHORIZE_URL": a.GitHubAuthorizeURL,
		"GITHUB_TOKEN_URL":     a.GitHubTokenURL,
		"GITHUB_USER_URL":      a.GitHubUserURL,
	} {
		u, err := url.Parse(raw)
		switch {
		case err != nil || u.Host == "" || u.User != nil || u.Fragment != "" || (u.Scheme != "https" && u.Scheme != "http"):
			r.fail(name, errors.New("must be an http or https URL"))
		case u.Scheme == "http" && !a.InsecureCookies:
			r.fail(name, errors.New("must use https unless "+Prefix+"INSECURE_COOKIES is set"))
		}
	}
	if a.PublicURL != "" {
		if u, err := url.Parse(a.PublicURL); err == nil && u.Scheme == "http" && !a.InsecureCookies {
			r.fail("PUBLIC_API_URL", errors.New("must use https unless "+Prefix+"INSECURE_COOKIES is set"))
		}
	}
	if !a.InsecureCookies {
		return
	}
	for _, origin := range origins {
		if !loopbackURL(origin) {
			r.fail("INSECURE_COOKIES", fmt.Errorf("is only allowed when every allowed origin is a loopback address, but %q is not", origin))
		}
	}
	if a.PublicURL != "" && !loopbackURL(a.PublicURL) {
		r.fail("INSECURE_COOKIES", errors.New("is only allowed when PUBLIC_API_URL is a loopback address"))
	}
}

// validateServe checks the settings only the API needs.
func (a Auth) validateServe() []error {
	var errs []error
	if a.GitHubClientID == "" {
		errs = append(errs, fmt.Errorf("%sGITHUB_CLIENT_ID: is required", Prefix))
	}
	if a.GitHubClientSecret.Reveal() == "" {
		errs = append(errs, fmt.Errorf("%sGITHUB_CLIENT_SECRET: is required", Prefix))
	}
	if len(a.AllowedLogins) == 0 {
		errs = append(errs, fmt.Errorf("%sALLOWED_LOGINS: at least one login is required", Prefix))
	}
	if a.PublicURL == "" {
		errs = append(errs, fmt.Errorf("%sPUBLIC_API_URL: is required", Prefix))
	}
	return errs
}

// LoginAllowed reports whether a GitHub login is on the list, ignoring case.
func (a Auth) LoginAllowed(login string) bool {
	return slices.Contains(a.AllowedLogins, strings.ToLower(login))
}

func (r *reader) duration(name string, fallback time.Duration) time.Duration {
	d, err := time.ParseDuration(r.value(name, fallback.String()))
	if err != nil || d < time.Minute || d > maxSessionLifetime {
		r.fail(name, errors.New("must be a duration like 168h between 1m and 8760h"))
		return fallback
	}
	return d
}

func parseBool(s string) (bool, error) {
	switch strings.ToLower(s) {
	case "true", "1", "yes":
		return true, nil
	case "false", "0", "no":
		return false, nil
	}
	return false, errors.New("must be true or false")
}

// parseBaseURL accepts scheme, host and an optional path prefix, and returns
// it without a trailing slash.
func parseBaseURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" ||
		u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return "", fmt.Errorf("%q is not a URL like https://api.example.com", raw)
	}
	u.Scheme = strings.ToLower(u.Scheme)
	u.Host = strings.ToLower(u.Host)
	return strings.TrimRight(u.String(), "/"), nil
}

// loopbackURL reports whether the host of a URL is localhost or a loopback address.
func loopbackURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	host := u.Hostname()
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func validHeaderName(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-':
		default:
			return false
		}
	}
	return true
}
