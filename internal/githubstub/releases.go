// SPDX-License-Identifier: Elastic-2.0

package githubstub

import (
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
)

// The endpoints that the server compares a release with the tags with. A test or
// a person sets the history, the tags and the pull requests of a repository:
//
//	curl -X PUT http://localhost:8081/stub/repos/OWNER/REPO/releases \
//	  -d '{"commits":["aaaaaaa1","aaaaaaa2"],"tags":[{"name":"v0.9.0","sha":"aaaaaaa1"}],
//	       "pull_requests":[{"number":7,"merged":true,"merge_commit_sha":"aaaaaaa2"}]}'
//
// The commits are one line of history, the oldest first: a commit contains every
// commit before it. "refuse_pull_requests": true stands for an installation
// without Pull requests: read, for every repository.

// Releases is what the stand-in knows of the releases of a repository.
type Releases struct {
	Commits      []string      `json:"commits"`
	Tags         []Tag         `json:"tags"`
	PullRequests []PullRequest `json:"pull_requests"`
}

// Tag is a tag and its commit.
type Tag struct {
	Name string `json:"name"`
	SHA  string `json:"sha"`
}

// PullRequest is a pull request of the repository.
type PullRequest struct {
	Number         int    `json:"number"`
	Merged         bool   `json:"merged"`
	MergeCommitSHA string `json:"merge_commit_sha"`
}

// SetReleases replaces the history, tags and pull requests of a repository.
func (s *Stub) SetReleases(owner, repo string, releases Releases) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.releases[strings.ToLower(owner+"/"+repo)] = releases
}

// RefusePullRequests makes the stand-in refuse a token that asks for the pull
// request permission.
func (s *Stub) RefusePullRequests(refuse bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refusePullRequest = refuse
}

func (s *Stub) refusesToken(w http.ResponseWriter, r *http.Request) bool {
	var body struct {
		Permissions map[string]string `json:"permissions"`
	}
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body)
	s.mu.Lock()
	refuse := s.refusePullRequest
	s.mu.Unlock()
	if !refuse || body.Permissions["pull_requests"] == "" {
		return false
	}
	writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"message": "The permissions requested are not granted to this installation."})
	return true
}

func (s *Stub) registerReleases(mux *http.ServeMux) {
	mux.HandleFunc("PUT /stub/repos/{owner}/{repo}/releases", s.putReleases)
	mux.HandleFunc("GET /repos/{owner}/{repo}/tags", s.tags)
	mux.HandleFunc("GET /repos/{owner}/{repo}/pulls/{number}", s.pull)
	mux.HandleFunc("GET /repos/{owner}/{repo}/compare/{range}", s.compare)
}

func (s *Stub) putReleases(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Releases
		RefusePullRequests bool `json:"refuse_pull_requests"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "commits, tags and pull_requests are expected"})
		return
	}
	s.SetReleases(r.PathValue("owner"), r.PathValue("repo"), body.Releases)
	s.RefusePullRequests(body.RefusePullRequests)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Stub) releasesOf(r *http.Request) Releases {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.releases[strings.ToLower(r.PathValue("owner")+"/"+r.PathValue("repo"))]
}

func (s *Stub) tags(w http.ResponseWriter, r *http.Request) {
	if !s.checkInstallationToken(w, r) {
		return
	}
	all := s.releasesOf(r).Tags
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	out := []map[string]any{}
	from := (max(page, 1) - 1) * 100
	for i := from; i >= 0 && i < min(from+100, len(all)); i++ {
		out = append(out, map[string]any{"name": all[i].Name, "commit": map[string]string{"sha": all[i].SHA}})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Stub) pull(w http.ResponseWriter, r *http.Request) {
	if !s.checkInstallationToken(w, r) {
		return
	}
	for _, p := range s.releasesOf(r).PullRequests {
		if strconv.Itoa(p.Number) == r.PathValue("number") {
			writeJSON(w, http.StatusOK, map[string]any{"number": p.Number, "merged": p.Merged, "merge_commit_sha": p.MergeCommitSHA})
			return
		}
	}
	writeJSON(w, http.StatusNotFound, map[string]string{"message": "Not Found"})
}

func (s *Stub) compare(w http.ResponseWriter, r *http.Request) {
	if !s.checkInstallationToken(w, r) {
		return
	}
	base, head, _ := strings.Cut(r.PathValue("range"), "...")
	commits := s.releasesOf(r).Commits
	from, to := slices.Index(commits, base), slices.Index(commits, head)
	if from < 0 || to < 0 {
		writeJSON(w, http.StatusNotFound, map[string]string{"message": "Not Found"})
		return
	}
	status := "identical"
	switch {
	case to > from:
		status = "ahead"
	case to < from:
		status = "behind"
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": status})
}
