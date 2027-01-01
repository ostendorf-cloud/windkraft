// SPDX-License-Identifier: Elastic-2.0

package auth

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/ostendorf-cloud/windkraft/internal/token"
)

// ErrReturnTo says the return_to of a sign-in is not a path of the web app.
var ErrReturnTo = errors.New("return_to is not a path of the web app")

// MaxReturnTo is the longest return_to the contract allows.
const MaxReturnTo = 512

// CleanReturnTo checks a return_to and returns it. An empty value means the
// root of the web app. A valid value is a path: it starts with one slash and
// holds no backslash, no control character, no empty segment ("//") and no
// "." or ".." segment, in plain or percent-encoded form, so it can only ever
// name a place on the origin of the web app. The query and the fragment are
// not looked at.
func CleanReturnTo(v string) (string, error) {
	if v == "" {
		return "/", nil
	}
	if len(v) > MaxReturnTo || v[0] != '/' {
		return "", ErrReturnTo
	}
	if len(v) > 1 && (v[1] == '/' || v[1] == '\\') {
		return "", ErrReturnTo
	}
	for i := range len(v) {
		if c := v[i]; c < 0x20 || c == 0x7f || c == '\\' || c >= 0x80 {
			return "", ErrReturnTo
		}
	}
	path, _, _ := strings.Cut(v, "?")
	path, _, _ = strings.Cut(path, "#")
	decoded, err := url.PathUnescape(path)
	if err != nil || strings.Contains(decoded, "\\") || strings.Contains(decoded, "//") {
		return "", ErrReturnTo
	}
	for seg := range strings.SplitSeq(decoded, "/") {
		if seg == "." || seg == ".." {
			return "", ErrReturnTo
		}
	}
	// Resolved against the origin the path must stay on the origin.
	u, err := url.Parse("https://origin.invalid" + v)
	if err != nil || u.Host != "origin.invalid" || u.User != nil {
		return "", ErrReturnTo
	}
	return v, nil
}

// StartResult is the answer to the start of a sign-in.
type StartResult struct {
	// Location is the authorize URL of GitHub.
	Location string
	// Cookie binds the sign-in to the browser that started it.
	Cookie *http.Cookie
}

// StartLogin begins a sign-in: it stores a state and a PKCE verifier and
// returns the URL of GitHub. returnTo must have passed CleanReturnTo.
func (s *Service) StartLogin(ctx context.Context, returnTo string) (StartResult, error) {
	returnTo, err := CleanReturnTo(returnTo)
	if err != nil {
		return StartResult{}, err
	}
	state, stateHash, err := token.NewWithPrefix(s.random, "")
	if err != nil {
		return StartResult{}, err
	}
	verifier, challenge, err := token.NewWithPrefix(s.random, "")
	if err != nil {
		return StartResult{}, err
	}
	if err := s.insertLoginAttempt(ctx, stateHash, verifier, returnTo, s.now()); err != nil {
		return StartResult{}, fmt.Errorf("store the sign-in: %w", err)
	}

	u, err := url.Parse(s.cfg.GitHubAuthorizeURL)
	if err != nil {
		return StartResult{}, errors.New("the authorize URL is not valid")
	}
	q := u.Query()
	q.Set("client_id", s.cfg.GitHubClientID)
	q.Set("redirect_uri", s.cfg.CallbackURL())
	q.Set("state", state)
	q.Set("code_challenge", base64.RawURLEncoding.EncodeToString(challenge))
	q.Set("code_challenge_method", "S256")
	u.RawQuery = q.Encode()

	return StartResult{
		Location: u.String(),
		Cookie:   s.newCookie(s.LoginCookieName(state), state, loginAttemptTTL),
	}, nil
}

// FinishInput is what the callback of GitHub carries.
type FinishInput struct {
	Code          string
	State         string
	ProviderError string
	// LoginCookie is the value of the cookie StartLogin set. Its name is
	// Service.LoginCookieName of the state.
	LoginCookie string
	// SessionToken is the session the browser holds, or empty. It is replaced.
	SessionToken string
}

// FinishResult tells the caller where to send the browser. The caller always
// redirects to Location and sets the cookies.
type FinishResult struct {
	// Location is on the origin of the web app.
	Location string
	// Cookies are the cookies to set: the new session on success, and the
	// removal of the login cookie always.
	Cookies []*http.Cookie
	// Code is empty on success, else one of the error codes of the redirect.
	Code string
	// Reason is a fixed text for the log, and Err the cause. Neither holds a secret.
	Reason string
	Err    error
}

// FinishLogin completes a sign-in. It never returns an error: every failure
// is a redirect to the web app with an error code.
func (s *Service) FinishLogin(ctx context.Context, in FinishInput) FinishResult {
	res := FinishResult{}
	if in.State != "" {
		res.Cookies = append(res.Cookies, s.clear(s.LoginCookieName(in.State)))
	}
	fail := func(code, reason string, err error) FinishResult {
		res.Location = s.origin + "/?error=" + code
		res.Code, res.Reason, res.Err = code, reason, err
		return res
	}

	// The state of the URL must be the one of the cookie: the sign-in ends in
	// the browser that started it.
	if in.State == "" || in.LoginCookie == "" || !equal([]byte(in.State), []byte(in.LoginCookie)) {
		return fail(CodeUnauthenticated, "state does not match the browser", nil)
	}
	verifier, returnTo, expiresAt, err := s.consumeLoginAttempt(ctx, token.Hash(in.State))
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return fail(CodeUnauthenticated, "state is unknown or used", nil)
	case err != nil:
		return fail(CodeInternal, "read the sign-in", err)
	case !s.now().Before(expiresAt):
		return fail(CodeUnauthenticated, "state expired", nil)
	}
	if in.ProviderError != "" {
		return fail(CodeUnauthenticated, "github reported an error", nil)
	}
	if in.Code == "" {
		return fail(CodeUnauthenticated, "no code", nil)
	}

	accessToken, err := s.exchangeCode(ctx, in.Code, verifier)
	switch {
	case errors.Is(err, errRejected):
		return fail(CodeUnauthenticated, "github rejected the code", nil)
	case err != nil:
		return fail(CodeInternal, "exchange the code", err)
	}
	gh, err := s.fetchUser(ctx, accessToken)
	if err != nil {
		return fail(CodeInternal, "read the github user", err)
	}
	if !s.cfg.Allowed(gh.ID, gh.Login) {
		return fail(CodeLoginNotAllowed, "person is not on the list", nil)
	}

	sessionToken, sessionHash, err := token.NewWithPrefix(s.random, "")
	if err != nil {
		return fail(CodeInternal, "make a session token", err)
	}
	var oldHash []byte
	if token.Shape(in.SessionToken, "") {
		oldHash = token.Hash(in.SessionToken)
	}
	if _, err := s.startSession(ctx, gh, sessionHash, oldHash); err != nil {
		if errors.Is(err, errLoginTaken) {
			return fail(CodeLoginNotAllowed, "login belongs to another account", nil)
		}
		return fail(CodeInternal, "store the session", err)
	}
	if clean, err := CleanReturnTo(returnTo); err == nil {
		returnTo = clean
	} else {
		returnTo = "/"
	}
	res.Location = s.origin + returnTo
	res.Cookies = append(res.Cookies, s.newCookie(s.cfg.SessionCookieName(), sessionToken, s.cfg.SessionLifetime))
	return res
}
