// SPDX-License-Identifier: Elastic-2.0

package config

import (
	"crypto/rsa"
	"errors"
	"net/url"
	"regexp"
	"strings"
)

// GitHubChecksApp holds the settings of the GitHub App the server reads the
// default branches with. It is off without an ID. It is an App of its own, which
// may only read, not the GitHubApp of the issues.
type GitHubChecksApp struct {
	// ID is the ID of the App.
	ID string
	// PrivateKey is the RSA key of the App in PEM form. It signs its tokens.
	PrivateKey Secret
	// WebhookSecret signs the webhooks of the App. Empty turns the webhook off.
	WebhookSecret Secret
	// APIURL is the address of the API of GitHub without a trailing slash. A
	// stand-in may replace it.
	APIURL string
}

// Enabled reports whether the App is set up.
func (g GitHubChecksApp) Enabled() bool { return g.ID != "" && g.PrivateKey.Reveal() != "" }

// Key parses the private key of the App.
func (g GitHubChecksApp) Key() (*rsa.PrivateKey, error) {
	return ParsePrivateKey(g.PrivateKey.Reveal())
}

var appIDPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)

// loadGitHubChecksApp reads the settings of the App. insecure allows a plain http
// address for a stand-in, as for the other addresses of GitHub.
func loadGitHubChecksApp(r *reader, insecure bool) GitHubChecksApp {
	g := GitHubChecksApp{
		ID:            r.value("GITHUB_CHECKS_APP_ID", ""),
		WebhookSecret: Secret(r.secret("GITHUB_CHECKS_APP_WEBHOOK_SECRET")),
		APIURL:        strings.TrimRight(r.value("GITHUB_API_URL", DefaultGitHubAPIURL), "/"),
	}
	g.PrivateKey = Secret(r.secret("GITHUB_CHECKS_APP_PRIVATE_KEY"))
	key := g.PrivateKey.Reveal()
	switch {
	case g.ID == "" && key != "":
		r.fail("GITHUB_CHECKS_APP_ID", errors.New("is required with "+Prefix+"GITHUB_CHECKS_APP_PRIVATE_KEY"))
	case g.ID == "" && g.WebhookSecret.Reveal() != "":
		r.fail("GITHUB_CHECKS_APP_ID", errors.New("is required with "+Prefix+"GITHUB_CHECKS_APP_WEBHOOK_SECRET"))
	case g.ID != "" && key == "":
		r.fail("GITHUB_CHECKS_APP_PRIVATE_KEY", errors.New("is required with "+Prefix+"GITHUB_CHECKS_APP_ID"))
	case g.ID != "" && !appIDPattern.MatchString(g.ID):
		r.fail("GITHUB_CHECKS_APP_ID", errors.New("is not a valid App ID"))
	}
	if key != "" {
		if _, err := g.Key(); err != nil {
			// The error of the parser is dropped: it can quote the key.
			r.fail("GITHUB_CHECKS_APP_PRIVATE_KEY", errors.New("is not an RSA private key in PEM form"))
		}
	}
	// The API address is shared with the App of the issues, which has its own
	// check. The stricter rule applies only with this App, so that an
	// installation without it starts as before.
	if g.ID == "" {
		return g
	}
	u, err := url.Parse(g.APIURL)
	switch {
	case err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "https" && u.Scheme != "http"):
		r.fail("GITHUB_API_URL", errors.New("must be an http or https URL"))
	case u.Scheme == "http" && (!insecure || !localHost(u.Hostname())):
		r.fail("GITHUB_API_URL", errors.New("must use https. Plain http is allowed with "+Prefix+"INSECURE_COOKIES for a loopback address or a host name without dots, such as a Compose service"))
	}
	return g
}
