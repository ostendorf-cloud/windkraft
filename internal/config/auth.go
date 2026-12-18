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
	"strconv"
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
	// AllowedGitHubIDs are the numeric GitHub IDs that may sign in. An ID
	// survives a rename of the account, so it is the safer form.
	AllowedGitHubIDs []int64
	// PublicURL is the public base URL of the API without a trailing slash.
	PublicURL string
	// WebPath is the path prefix of the web app when it lives below a path of
	// its host, such as /app. Empty means the root. The redirects after the
	// sign-in go to the first allowed origin plus this path.
	WebPath string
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

// LoginCookieName is the name of the cookie that binds one started sign-in to
// its browser. The suffix tells two sign-ins in one browser apart.
func (a Auth) LoginCookieName(suffix string) string {
	return a.cookiePrefix() + "login-" + suffix
}

func (a Auth) cookiePrefix() string {
	if a.InsecureCookies {
		return "windkraft_"
	}
	return "__Host-"
}

// CallbackURL is the redirect URL registered at GitHub.
func (a Auth) CallbackURL() string { return a.PublicURL + "/v1/auth/github/callback" }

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

	for _, raw := range splitList(r.value("ALLOWED_GITHUB_IDS", "")) {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || id <= 0 || strconv.FormatInt(id, 10) != raw {
			r.fail("ALLOWED_GITHUB_IDS", fmt.Errorf("%q is not a numeric GitHub ID", raw))
			continue
		}
		if !slices.Contains(a.AllowedGitHubIDs, id) {
			a.AllowedGitHubIDs = append(a.AllowedGitHubIDs, id)
		}
	}

	if raw := r.value("PUBLIC_API_URL", ""); raw != "" {
		pub, err := parseBaseURL(raw)
		if err != nil {
			r.fail("PUBLIC_API_URL", err)
		}
		a.PublicURL = pub
	}

	if raw := r.value("WEB_PATH", ""); raw != "" {
		if !webPathPattern.MatchString(raw) {
			r.fail("WEB_PATH", errors.New("must be empty or a path like /app, without a trailing slash"))
		} else {
			a.WebPath = raw
		}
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
		case u.Scheme == "http" && (!a.InsecureCookies || !localHost(u.Hostname())):
			r.fail(name, errors.New("must use https. Plain http is allowed with "+Prefix+"INSECURE_COOKIES for a loopback address or a host name without dots, such as a Compose service"))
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
	if len(a.AllowedLogins) == 0 && len(a.AllowedGitHubIDs) == 0 {
		errs = append(errs, fmt.Errorf("%sALLOWED_LOGINS: at least one login or %sALLOWED_GITHUB_IDS entry is required", Prefix, Prefix))
	}
	if a.PublicURL == "" {
		errs = append(errs, fmt.Errorf("%sPUBLIC_API_URL: is required", Prefix))
	}
	return errs
}

// Allowed reports whether a person may sign in: the GitHub ID is on the list
// of IDs, or the login is on the list of logins, ignoring case.
func (a Auth) Allowed(id int64, login string) bool {
	return slices.Contains(a.AllowedGitHubIDs, id) || slices.Contains(a.AllowedLogins, strings.ToLower(login))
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

// localHost reports whether a host is localhost, a loopback address or a name
// without dots, like the name of a Compose service.
func localHost(host string) bool {
	if host == "localhost" || singleLabel.MatchString(host) {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// webPathPattern matches a path prefix of plain segments: /app, /apps/windkraft.
var webPathPattern = regexp.MustCompile(`^(/[A-Za-z0-9][A-Za-z0-9._~-]*)+$`)

// singleLabel matches a host name without dots that starts with a letter, so
// an all-digit host, which a resolver may read as an address, does not pass.
var singleLabel = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9-]*$`)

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
