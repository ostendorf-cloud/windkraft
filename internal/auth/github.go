// SPDX-License-Identifier: Elastic-2.0

package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

const maxGitHubBody = 1 << 20

// errRejected says GitHub refused the code: it is wrong, used or expired, or
// the person denied the access. It is not a fault of the server.
var errRejected = errors.New("github rejected the sign-in")

// githubUser is what the server reads about a person.
type githubUser struct {
	ID        int64
	Login     string
	Name      *string
	AvatarURL string
}

var githubLogin = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})$`)

// exchangeCode trades the code and the PKCE verifier for an access token. The
// secret goes in the body of the request and into no error.
func (s *Service) exchangeCode(ctx context.Context, code, verifier string) (string, error) {
	form := url.Values{
		"client_id":     {s.cfg.GitHubClientID},
		"client_secret": {s.cfg.GitHubClientSecret.Reveal()},
		"code":          {code},
		"redirect_uri":  {s.cfg.CallbackURL()},
		"code_verifier": {verifier},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.cfg.GitHubTokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", errors.New("build the token request")
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "windkraft")

	var out struct {
		AccessToken string `json:"access_token"`
		Error       string `json:"error"`
	}
	status, err := s.doJSON(req, &out)
	if err != nil {
		return "", fmt.Errorf("call the token endpoint: %w", err)
	}
	switch out.Error {
	case "":
	case "bad_verification_code", "access_denied":
		return "", errRejected
	default:
		// For example incorrect_client_credentials or redirect_uri_mismatch: the
		// operator has to fix the setup. The codes of GitHub hold no secret.
		return "", fmt.Errorf("the token endpoint answered with the error %q", sanitize(out.Error))
	}
	if status != http.StatusOK || out.AccessToken == "" {
		return "", fmt.Errorf("the token endpoint answered with status %d and no token", status)
	}
	return out.AccessToken, nil
}

// fetchUser reads the person behind an access token.
func (s *Service) fetchUser(ctx context.Context, accessToken string) (githubUser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.cfg.GitHubUserURL, nil)
	if err != nil {
		return githubUser{}, errors.New("build the user request")
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "windkraft")

	var out struct {
		ID        int64   `json:"id"`
		Login     string  `json:"login"`
		Name      *string `json:"name"`
		AvatarURL string  `json:"avatar_url"`
	}
	status, err := s.doJSON(req, &out)
	if err != nil {
		return githubUser{}, fmt.Errorf("call the user endpoint: %w", err)
	}
	if status != http.StatusOK {
		return githubUser{}, fmt.Errorf("the user endpoint answered with status %d", status)
	}
	if out.ID <= 0 || !githubLogin.MatchString(out.Login) {
		return githubUser{}, errors.New("the user endpoint answered with an unusable user")
	}
	// The web app shows the avatar. Only https is stored, in local mode http too.
	avatar := out.AvatarURL
	if u, err := url.Parse(avatar); err != nil || u.Host == "" ||
		(u.Scheme != "https" && (u.Scheme != "http" || !s.cfg.InsecureCookies)) {
		avatar = ""
	}
	name := out.Name
	if name != nil && strings.TrimSpace(*name) == "" {
		name = nil
	}
	return githubUser{ID: out.ID, Login: out.Login, Name: name, AvatarURL: avatar}, nil
}

// doJSON sends the request and decodes a JSON body of at most 1 MiB. The
// errors it returns name no URL query and no header.
func (s *Service) doJSON(req *http.Request, out any) (int, error) {
	resp, err := s.http.Do(req)
	if err != nil {
		// The text of a transport error holds the URL and the cause only, but the
		// cause stays out as well: it is not needed and cannot be proven clean.
		return 0, errors.New("the request failed")
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxGitHubBody))
	if err != nil {
		return resp.StatusCode, errors.New("the answer could not be read")
	}
	if err := json.Unmarshal(body, out); err != nil {
		return resp.StatusCode, fmt.Errorf("the answer is not JSON (status %d)", resp.StatusCode)
	}
	return resp.StatusCode, nil
}

// sanitize keeps a provider error code short and plain before it is logged.
func sanitize(s string) string {
	if len(s) > 60 {
		s = s[:60]
	}
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r > 0x7e {
			return '?'
		}
		return r
	}, s)
}
