// SPDX-License-Identifier: Elastic-2.0

package githubstub

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

// The endpoints that the server reads a default branch with. The GitHub App that
// reads the checks finds its installation and its token like the one of the
// issues (app.go), and the stand-in treats it as installed on every repository.
// A test or a person sets the checks of a branch:
//
//	curl -X PUT http://localhost:8081/stub/repos/OWNER/REPO/checks \
//	  -d '{"branch":"main","runs":[{"name":"test","conclusion":"failure"}]}'
//
// A run without a conclusion still runs. An empty list is a commit without checks.

// CheckRun is one check run the stand-in reports.
type CheckRun struct {
	Name       string `json:"name"`
	Conclusion string `json:"conclusion"`
}

type branchHead struct {
	sha  string
	runs []CheckRun
}

// SetChecks gives a branch a new head commit with these check runs.
func (s *Stub) SetChecks(owner, repo, branch string, runs []CheckRun) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.commits++
	sum := sha256.Sum256(fmt.Appendf(nil, "%s/%s@%s#%d", owner, repo, branch, s.commits))
	s.heads[headKey(owner, repo, branch)] = branchHead{sha: hex.EncodeToString(sum[:20]), runs: runs}
}

func headKey(owner, repo, branch string) string {
	return strings.ToLower(owner+"/"+repo) + "@" + branch
}

func (s *Stub) registerChecks(mux *http.ServeMux) {
	mux.HandleFunc("PUT /stub/repos/{owner}/{repo}/checks", s.putChecks)
	mux.HandleFunc("GET /repos/{owner}/{repo}/git/ref/heads/{branch...}", s.ref)
	mux.HandleFunc("GET /repos/{owner}/{repo}/commits/{sha}/check-runs", s.checkRuns)
}

func (s *Stub) putChecks(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Branch string     `json:"branch"`
		Runs   []CheckRun `json:"runs"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<16)
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Branch == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "branch and runs are required"})
		return
	}
	s.SetChecks(r.PathValue("owner"), r.PathValue("repo"), body.Branch, body.Runs)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Stub) ref(w http.ResponseWriter, r *http.Request) {
	if !s.checkInstallationToken(w, r) {
		return
	}
	s.mu.Lock()
	head, ok := s.heads[headKey(r.PathValue("owner"), r.PathValue("repo"), r.PathValue("branch"))]
	s.mu.Unlock()
	if !ok {
		head.sha = strings.Repeat("0", 40)
	}
	writeJSON(w, http.StatusOK, map[string]any{"object": map[string]string{"sha": head.sha}})
}

func (s *Stub) checkRuns(w http.ResponseWriter, r *http.Request) {
	if !s.checkInstallationToken(w, r) {
		return
	}
	prefix := strings.ToLower(r.PathValue("owner")+"/"+r.PathValue("repo")) + "@"
	runs := []map[string]any{}
	s.mu.Lock()
	for key, head := range s.heads {
		if !strings.HasPrefix(key, prefix) || head.sha != r.PathValue("sha") {
			continue
		}
		for i, c := range head.runs {
			run := map[string]any{
				"name": c.Name, "status": "completed", "conclusion": c.Conclusion,
				"html_url": fmt.Sprintf("https://github.com/%s/%s/runs/%d", r.PathValue("owner"), r.PathValue("repo"), i+1),
			}
			if c.Conclusion == "" {
				run["status"], run["conclusion"] = "in_progress", nil
			}
			runs = append(runs, run)
		}
	}
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"total_count": len(runs), "check_runs": runs})
}
