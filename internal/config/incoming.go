// SPDX-License-Identifier: Elastic-2.0

package config

import (
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// The default endpoints of the two systems issues come from.
const (
	DefaultGitHubAPIURL = "https://api.github.com"
	DefaultLinearAPIURL = "https://api.linear.app/graphql"
)

// Incoming holds the credentials of the sources: where issues come from. A
// kind without credentials is off.
type Incoming struct {
	GitHub GitHubApp
	Linear Linear
}

// GitHubApp is the GitHub App windkraft acts as. It is not the OAuth App of the
// sign-in.
type GitHubApp struct {
	// AppID is the ID of the App.
	AppID string
	// PrivateKey is the PEM private key of the App. A secret.
	PrivateKey Secret
	// WebhookSecret signs the deliveries of the App. A secret.
	WebhookSecret Secret
	// APIURL is the base of the GitHub API, for GitHub Enterprise Server and tests.
	APIURL string
}

// Enabled reports whether GitHub issues are on.
func (g GitHubApp) Enabled() bool {
	return g.AppID != "" && g.PrivateKey.Reveal() != "" && g.WebhookSecret.Reveal() != ""
}

// Key parses the private key of the App.
func (g GitHubApp) Key() (*rsa.PrivateKey, error) { return ParsePrivateKey(g.PrivateKey.Reveal()) }

// Linear is the access to one Linear workspace by a personal API key.
type Linear struct {
	// APIKey is the personal API key. A secret.
	APIKey Secret
	// WebhookSecret is the signing secret of the webhook. A secret.
	WebhookSecret Secret
	// APIURL is the GraphQL endpoint, for tests.
	APIURL string
	// Users is the Linear email of each GitHub login in lower case. A person
	// without an entry may add no Linear source.
	Users map[string]string
}

// Enabled reports whether Linear issues are on.
func (l Linear) Enabled() bool { return l.APIKey.Reveal() != "" && l.WebhookSecret.Reveal() != "" }

// ParsePrivateKey reads an RSA private key in PEM form, as PKCS#1 or PKCS#8.
func ParsePrivateKey(raw string) (*rsa.PrivateKey, error) {
	// A key in an environment variable often has its line breaks written as \n.
	if !strings.Contains(raw, "\n") {
		raw = strings.ReplaceAll(raw, `\n`, "\n")
	}
	block, _ := pem.Decode([]byte(raw))
	if block == nil {
		return nil, errors.New("is not a PEM block")
	}
	if key, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return key, nil
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, errors.New("is not an RSA private key in PKCS#1 or PKCS#8 form")
	}
	key, ok := parsed.(*rsa.PrivateKey)
	if !ok {
		return nil, errors.New("is not an RSA private key")
	}
	return key, nil
}

func loadIncoming(r *reader) Incoming {
	in := Incoming{
		GitHub: GitHubApp{
			AppID:         r.value("GITHUB_APP_ID", ""),
			PrivateKey:    Secret(r.secret("GITHUB_APP_PRIVATE_KEY")),
			WebhookSecret: Secret(r.secret("GITHUB_WEBHOOK_SECRET")),
			APIURL:        strings.TrimRight(r.value("GITHUB_API_URL", DefaultGitHubAPIURL), "/"),
		},
		Linear: Linear{
			APIKey:        Secret(r.secret("LINEAR_API_KEY")),
			WebhookSecret: Secret(r.secret("LINEAR_WEBHOOK_SECRET")),
			APIURL:        r.value("LINEAR_API_URL", DefaultLinearAPIURL),
		},
	}
	g := in.GitHub
	set := []bool{g.AppID != "", g.PrivateKey.Reveal() != "", g.WebhookSecret.Reveal() != ""}
	if anySet, allSet := anyTrue(set), allTrue(set); anySet && !allSet {
		r.fail("GITHUB_APP_ID", errors.New("set the App ID, the private key and the webhook secret together, or none of them"))
	} else if allSet {
		if _, err := g.Key(); err != nil {
			// The error of the parser is dropped: it can quote the key.
			r.fail("GITHUB_APP_PRIVATE_KEY", err)
		}
	}
	checkHTTPURL(r, "GITHUB_API_URL", g.APIURL)
	l := in.Linear
	if (l.APIKey.Reveal() != "") != (l.WebhookSecret.Reveal() != "") {
		r.fail("LINEAR_API_KEY", errors.New("set the API key and the webhook secret together, or neither"))
	}
	checkHTTPURL(r, "LINEAR_API_URL", l.APIURL)
	in.Linear.Users = loadLinearUsers(r)
	return in
}

// loadLinearUsers reads LINEAR_USERS: entries login=email, separated by
// commas. An error names the login or the place of the entry, never the email.
func loadLinearUsers(r *reader) map[string]string {
	const name = "LINEAR_USERS"
	var users map[string]string
	for i, entry := range splitList(r.value(name, "")) {
		login, email, found := strings.Cut(entry, "=")
		login, email = strings.TrimSpace(login), strings.TrimSpace(email)
		switch {
		case !found || !loginPattern.MatchString(login):
			r.fail(name, fmt.Errorf("entry %d is not login=email with a GitHub login", i+1))
		case !strings.Contains(email, "@"):
			r.fail(name, fmt.Errorf("the entry of %q has no email address", login))
		default:
			login = strings.ToLower(login)
			if _, twice := users[login]; twice {
				r.fail(name, fmt.Errorf("%q is named twice", login))
				continue
			}
			if users == nil {
				users = map[string]string{}
			}
			users[login] = email
		}
	}
	return users
}

func checkHTTPURL(r *reader, name, raw string) {
	// The error of the parser is dropped: it quotes the URL.
	if u, err := url.Parse(raw); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		r.fail(name, errors.New("must be an absolute http:// or https:// URL"))
	}
}

func anyTrue(v []bool) bool {
	for _, b := range v {
		if b {
			return true
		}
	}
	return false
}

func allTrue(v []bool) bool {
	for _, b := range v {
		if !b {
			return false
		}
	}
	return true
}
