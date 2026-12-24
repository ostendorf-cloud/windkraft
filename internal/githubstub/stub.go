// SPDX-License-Identifier: Elastic-2.0

// Package githubstub imitates the three endpoints of GitHub that the sign-in
// uses, the endpoints of a GitHub App for issues (app.go), those a default
// branch is read with (checks.go) and those a release is compared with the tags
// with (releases.go), so a person can sign in during local development without a GitHub
// App, and the tests can run the whole flow over real HTTP. It approves every
// sign-in as one configured test user. It is not secure and never part of a
// release.
package githubstub

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const codeTTL = 5 * time.Minute

// User is the test user the stub signs in.
type User struct {
	ID        int64
	Login     string
	Name      string
	AvatarURL string
}

// Config is the setup of a Stub.
type Config struct {
	ClientID     string
	ClientSecret string
	// RedirectURI is the only redirect URI the stub accepts. Without it the
	// stub refuses every authorize request.
	RedirectURI string
	User        User
}

type grant struct {
	challenge   string
	redirectURI string
	user        User
	expires     time.Time
}

// Stub is a stand-in for GitHub OAuth.
type Stub struct {
	cfg Config
	now func() time.Time

	mu         sync.Mutex
	user       User
	failToken  bool
	codes      map[string]grant
	tokens     map[string]User
	authorized int
	app        appState
	// heads are the branches with checks, commits counts the changes.
	heads   map[string]branchHead
	commits int
	// releases are the tags and pull requests by "owner/repo" in lower case.
	releases          map[string]Releases
	refusePullRequest bool
}

// New returns a Stub.
func New(cfg Config) *Stub {
	return &Stub{cfg: cfg, now: time.Now, user: cfg.User, codes: map[string]grant{}, tokens: map[string]User{}, heads: map[string]branchHead{}, releases: map[string]Releases{}}
}

// SetUser changes the user the next sign-ins approve.
func (s *Stub) SetUser(u User) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.user = u
}

// FailTokenExchange makes the token endpoint answer with a server error.
func (s *Stub) FailTokenExchange(fail bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failToken = fail
}

// Approvals is the number of authorize requests the stub approved.
func (s *Stub) Approvals() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.authorized
}

// Handler serves the endpoints of the stub.
func (s *Stub) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})
	mux.HandleFunc("GET /login/oauth/authorize", s.authorize)
	mux.HandleFunc("POST /login/oauth/access_token", s.token)
	mux.HandleFunc("GET /user", s.userInfo)
	s.registerApp(mux)
	s.registerChecks(mux)
	s.registerReleases(mux)
	return mux
}

func random() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// authorize approves at once and sends the browser back with a code.
func (s *Stub) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	redirect := q.Get("redirect_uri")
	switch {
	case q.Get("client_id") != s.cfg.ClientID:
		http.Error(w, "unknown client_id", http.StatusBadRequest)
		return
	case s.cfg.RedirectURI == "":
		http.Error(w, "no redirect_uri is configured", http.StatusInternalServerError)
		return
	case redirect != s.cfg.RedirectURI:
		http.Error(w, "redirect_uri does not match", http.StatusBadRequest)
		return
	case q.Get("state") == "":
		http.Error(w, "state is required", http.StatusBadRequest)
		return
	case q.Get("code_challenge") != "" && q.Get("code_challenge_method") != "S256":
		http.Error(w, "only S256 is supported", http.StatusBadRequest)
		return
	}
	// The target is the configured URI, never the value of the request.
	target, err := url.Parse(s.cfg.RedirectURI)
	if err != nil || (target.Scheme != "http" && target.Scheme != "https") || target.Host == "" {
		http.Error(w, "redirect_uri is not valid", http.StatusBadRequest)
		return
	}

	code := random()
	s.mu.Lock()
	s.authorized++
	s.codes[code] = grant{
		challenge: q.Get("code_challenge"), redirectURI: redirect,
		user: s.user, expires: s.now().Add(codeTTL),
	}
	s.mu.Unlock()

	tq := target.Query()
	tq.Set("code", code)
	tq.Set("state", q.Get("state"))
	target.RawQuery = tq.Encode()
	http.Redirect(w, r, target.String(), http.StatusFound)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// token trades a code for an access token. Like GitHub it answers an OAuth
// error with status 200 and an error field.
func (s *Stub) token(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<16)
	if err := r.ParseForm(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_request"})
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failToken {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "temporarily_unavailable"})
		return
	}
	if r.PostForm.Get("client_id") != s.cfg.ClientID ||
		subtle.ConstantTimeCompare([]byte(r.PostForm.Get("client_secret")), []byte(s.cfg.ClientSecret)) != 1 {
		writeJSON(w, http.StatusOK, map[string]string{"error": "incorrect_client_credentials"})
		return
	}
	code := r.PostForm.Get("code")
	g, ok := s.codes[code]
	delete(s.codes, code) // A code works once.
	if !ok || !s.now().Before(g.expires) {
		writeJSON(w, http.StatusOK, map[string]string{"error": "bad_verification_code"})
		return
	}
	if g.redirectURI != r.PostForm.Get("redirect_uri") {
		writeJSON(w, http.StatusOK, map[string]string{"error": "redirect_uri_mismatch"})
		return
	}
	if g.challenge != "" {
		sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
		if subtle.ConstantTimeCompare([]byte(base64.RawURLEncoding.EncodeToString(sum[:])), []byte(g.challenge)) != 1 {
			writeJSON(w, http.StatusOK, map[string]string{"error": "bad_verification_code"})
			return
		}
	}
	access := "stub_" + random()
	s.tokens[access] = g.user
	writeJSON(w, http.StatusOK, map[string]string{"access_token": access, "token_type": "bearer", "scope": ""})
}

func (s *Stub) userInfo(w http.ResponseWriter, r *http.Request) {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	s.mu.Lock()
	u, found := s.tokens[token]
	s.mu.Unlock()
	if !ok || !found {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"message": "Bad credentials"})
		return
	}
	avatar := u.AvatarURL
	if avatar == "" {
		avatar = "https://avatars.githubusercontent.com/u/1?v=4"
	}
	var name any
	if u.Name != "" {
		name = u.Name
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": u.ID, "login": u.Login, "name": name, "avatar_url": avatar})
}
