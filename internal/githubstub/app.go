// SPDX-License-Identifier: Elastic-2.0

package githubstub

import (
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

// AppIssue is an issue of the stub of the GitHub App endpoints.
type AppIssue struct {
	NodeID string
	Number int64
	Title  string
	Body   string
	Author string
	Labels []string
	// PullRequest marks an entry of the list that is a pull request.
	PullRequest bool
	UpdatedAt   time.Time
}

// AppComment is a comment the App wrote.
type AppComment struct {
	ID    int64
	Repo  string
	Issue int64
	Body  string
	// Edits counts the changes after the first write.
	Edits int
}

type appState struct {
	key       *rsa.PublicKey
	appID     string
	issues    map[string][]AppIssue
	comments  []*AppComment
	nextID    int64
	mints     int
	reinstall int
	failWrite int
	// users may read every repository, permissions overrides that for one
	// repository and login, and on uninstalled repositories the App is not.
	users       []User
	permissions map[string]AppPermission
	uninstalled map[string]bool
}

// AppPermission is what the stub answers about one login on one repository.
type AppPermission struct {
	// Status other than 0 is answered alone, for example 404 or 500.
	Status     int
	Permission string
	UserID     int64
}

// AddUser makes another account that may read every repository, like the one
// the stub signs in.
func (s *Stub) AddUser(u User) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.app.users = append(s.app.users, u)
}

// SetPermission sets what the stub answers about a login on a repository.
func (s *Stub) SetPermission(repo, login string, p AppPermission) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.app.permissions == nil {
		s.app.permissions = map[string]AppPermission{}
	}
	s.app.permissions[strings.ToLower(repo+" "+login)] = p
}

// SetInstalled installs the App on a repository, as it is by default, or takes
// it away.
func (s *Stub) SetInstalled(repo string, installed bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.app.uninstalled == nil {
		s.app.uninstalled = map[string]bool{}
	}
	s.app.uninstalled[strings.ToLower(repo)] = !installed
}

func (s *Stub) installed(r *http.Request) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.app.uninstalled[strings.ToLower(r.PathValue("owner")+"/"+r.PathValue("repo"))]
}

// SetApp makes the stub check the JWT of the App: signed with the key, issued by
// the App ID, valid for at most 10 minutes. Without it the stub only checks
// that a JWT is present.
func (s *Stub) SetApp(appID string, key *rsa.PublicKey) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.app.appID, s.app.key = appID, key
}

// SetIssues replaces the issues of a repository ("owner/repo").
func (s *Stub) SetIssues(repo string, issues ...AppIssue) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.app.issues == nil {
		s.app.issues = map[string][]AppIssue{}
	}
	s.app.issues[strings.ToLower(repo)] = issues
}

// Comments returns a copy of the comments the App wrote.
func (s *Stub) Comments() []AppComment {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]AppComment, 0, len(s.app.comments))
	for _, c := range s.app.comments {
		out = append(out, *c)
	}
	return out
}

// TokenMints is how many installation tokens the stub minted.
func (s *Stub) TokenMints() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.app.mints
}

// FailCommentWrites makes the next n writes of a comment answer with a server error.
func (s *Stub) FailCommentWrites(n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.app.failWrite = n
}

// stubInstallationID is the ID of the first installation. Every Reinstall counts it up.
const stubInstallationID = 4242

// Reinstall installs the App again: the installation gets a new ID, and the old
// ID and its token are refused.
func (s *Stub) Reinstall() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.app.reinstall++
}

// DeleteComment removes a comment, as a person on GitHub can.
func (s *Stub) DeleteComment(id int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.app.comments = slices.DeleteFunc(s.app.comments, func(c *AppComment) bool { return c.ID == id })
}

func (s *Stub) installationID() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return stubInstallationID + s.app.reinstall
}

// installationToken is the token of the current installation.
func (s *Stub) installationToken() string {
	return "ghs_stub_" + strconv.Itoa(s.installationID())
}

func (s *Stub) registerApp(mux *http.ServeMux) {
	mux.HandleFunc("GET /repos/{owner}/{repo}/installation", s.appInstallation)
	mux.HandleFunc("POST /app/installations/{id}/access_tokens", s.appToken)
	mux.HandleFunc("GET /repos/{owner}/{repo}/collaborators/{login}/permission", s.appPermission)
	mux.HandleFunc("GET /repos/{owner}/{repo}/issues", s.appListIssues)
	mux.HandleFunc("POST /repos/{owner}/{repo}/issues/{number}/comments", s.appCreateComment)
	mux.HandleFunc("PATCH /repos/{owner}/{repo}/issues/comments/{id}", s.appEditComment)
	mux.HandleFunc("GET /stub/comments", s.appShowComments)
}

// appShowComments lists the comments the App wrote, so a person who tries the
// sources locally can see that one comment is edited and not repeated.
func (s *Stub) appShowComments(w http.ResponseWriter, _ *http.Request) {
	type out struct {
		ID    int64  `json:"id"`
		Repo  string `json:"repo"`
		Issue int64  `json:"issue"`
		Body  string `json:"body"`
		Edits int    `json:"edits"`
	}
	list := []out{}
	for _, c := range s.Comments() {
		list = append(list, out(c))
	}
	writeJSON(w, http.StatusOK, list)
}

// checkJWT checks the bearer token of the request as the JWT of the App.
func (s *Stub) checkJWT(w http.ResponseWriter, r *http.Request) bool {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	parts := strings.Split(token, ".")
	if !ok || len(parts) != 3 {
		http.Error(w, "a JWT is required", http.StatusUnauthorized)
		return false
	}
	s.mu.Lock()
	key, appID := s.app.key, s.app.appID
	s.mu.Unlock()
	if key == nil {
		return true
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	raw, err2 := base64.RawURLEncoding.DecodeString(parts[1])
	var claims struct {
		Iat int64  `json:"iat"`
		Exp int64  `json:"exp"`
		Iss string `json:"iss"`
	}
	if err != nil || err2 != nil || rsa.VerifyPKCS1v15(key, crypto.SHA256, sum[:], sig) != nil || json.Unmarshal(raw, &claims) != nil ||
		claims.Iss != appID || claims.Exp-claims.Iat > 11*60 || time.Now().Unix() > claims.Exp {
		http.Error(w, "the JWT is not valid", http.StatusUnauthorized)
		return false
	}
	return true
}

// checkInstallationToken accepts the token of the current installation.
func (s *Stub) checkInstallationToken(w http.ResponseWriter, r *http.Request) bool {
	if r.Header.Get("Authorization") != "Bearer "+s.installationToken() {
		http.Error(w, "the installation token is not valid", http.StatusUnauthorized)
		return false
	}
	return true
}

func (s *Stub) appInstallation(w http.ResponseWriter, r *http.Request) {
	if !s.checkJWT(w, r) {
		return
	}
	if !s.installed(r) {
		http.NotFound(w, r)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": s.installationID()})
}

// appPermission answers the permission of a login: read for the users the stub
// knows and none for every other login, unless a test says otherwise.
func (s *Stub) appPermission(w http.ResponseWriter, r *http.Request) {
	if !s.checkInstallationToken(w, r) {
		return
	}
	if !s.installed(r) {
		http.NotFound(w, r)
		return
	}
	login := r.PathValue("login")
	s.mu.Lock()
	p, ok := s.app.permissions[strings.ToLower(r.PathValue("owner")+"/"+r.PathValue("repo")+" "+login)]
	if !ok {
		p = AppPermission{Permission: "none"}
		for _, u := range append([]User{s.user}, s.app.users...) {
			if strings.EqualFold(u.Login, login) {
				p = AppPermission{Permission: "read", UserID: u.ID}
			}
		}
	}
	s.mu.Unlock()
	if p.Status != 0 {
		http.Error(w, http.StatusText(p.Status), p.Status)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"permission": p.Permission, "user": map[string]any{"id": p.UserID, "login": login}})
}

func (s *Stub) appToken(w http.ResponseWriter, r *http.Request) {
	if !s.checkJWT(w, r) {
		return
	}
	if r.PathValue("id") != strconv.Itoa(s.installationID()) {
		http.NotFound(w, r)
		return
	}
	if s.refusesToken(w, r) {
		return
	}
	s.mu.Lock()
	s.app.mints++
	s.mu.Unlock()
	writeJSON(w, http.StatusCreated, map[string]any{"token": s.installationToken(), "expires_at": time.Now().Add(time.Hour).UTC().Format(time.RFC3339)})
}

func (s *Stub) appListIssues(w http.ResponseWriter, r *http.Request) {
	if !s.checkInstallationToken(w, r) {
		return
	}
	repo := strings.ToLower(r.PathValue("owner") + "/" + r.PathValue("repo"))
	s.mu.Lock()
	issues := s.app.issues[repo]
	s.mu.Unlock()
	since, _ := time.Parse(time.RFC3339, r.URL.Query().Get("since"))
	out := []map[string]any{}
	for _, i := range issues {
		if i.UpdatedAt.Before(since) {
			continue
		}
		labels := []map[string]string{}
		for _, l := range i.Labels {
			labels = append(labels, map[string]string{"name": l})
		}
		entry := map[string]any{
			"node_id": i.NodeID, "number": i.Number, "html_url": "https://github.com/" + repo + "/issues/" + strconv.FormatInt(i.Number, 10),
			"title": i.Title, "body": i.Body, "state": "open", "user": map[string]string{"login": i.Author}, "labels": labels,
		}
		if i.PullRequest {
			entry["pull_request"] = map[string]string{"url": "x"}
		}
		out = append(out, entry)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Stub) failing() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.app.failWrite > 0 {
		s.app.failWrite--
		return true
	}
	return false
}

func (s *Stub) appCreateComment(w http.ResponseWriter, r *http.Request) {
	if !s.checkInstallationToken(w, r) {
		return
	}
	if s.failing() {
		http.Error(w, "boom", http.StatusInternalServerError)
		return
	}
	var in struct {
		Body string `json:"body"`
	}
	number, err := strconv.ParseInt(r.PathValue("number"), 10, 64)
	if err != nil || json.NewDecoder(r.Body).Decode(&in) != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	s.app.nextID++
	c := &AppComment{ID: 1000 + s.app.nextID, Repo: strings.ToLower(r.PathValue("owner") + "/" + r.PathValue("repo")), Issue: number, Body: in.Body}
	s.app.comments = append(s.app.comments, c)
	s.mu.Unlock()
	writeJSON(w, http.StatusCreated, map[string]any{"id": c.ID})
}

func (s *Stub) appEditComment(w http.ResponseWriter, r *http.Request) {
	if !s.checkInstallationToken(w, r) {
		return
	}
	if s.failing() {
		http.Error(w, "boom", http.StatusInternalServerError)
		return
	}
	var in struct {
		Body string `json:"body"`
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || json.NewDecoder(r.Body).Decode(&in) != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.app.comments {
		if c.ID == id {
			c.Body = in.Body
			c.Edits++
			writeJSON(w, http.StatusOK, map[string]any{"id": c.ID})
			return
		}
	}
	http.NotFound(w, r)
}
