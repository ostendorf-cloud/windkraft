// SPDX-License-Identifier: Elastic-2.0

package httpserver

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/incoming"
)

// PatternGitHubChecksWebhook is the route of the webhook of the GitHub App that
// reads the checks. GitHub sends no session and no Origin: the signature of the
// body is its sign-in.
const PatternGitHubChecksWebhook = "POST " + apiBasePath + "/hooks/github-checks"

// GitHubChecksWebhook answers the webhooks of that App. It takes only the name
// of the repository from a push or a check suite and calls look. The state of
// the branch never comes from the payload. It limits the deliveries of one
// client address like the webhooks of the sources.
func GitHubChecksWebhook(secret []byte, ipHeader string, look func(owner, repo string)) http.Handler {
	limiter := auth.NewLimiter(hookRateLimit, hookRateWindow, nil)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if ok, wait := limiter.Allow(clientKey(r, ipHeader)); !ok {
			e := *ErrRateLimited
			e.Header = http.Header{"Retry-After": {auth.RetryAfter(wait)}}
			WriteProblem(w, r, &e)
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			requestError(w, r, err)
			return
		}
		if len(secret) == 0 || incoming.VerifyGitHubSignature(secret, r, body) != nil {
			WriteProblem(w, r, ErrUnauthenticated)
			return
		}
		switch r.Header.Get("X-GitHub-Event") {
		case "push", "check_suite":
			var payload struct {
				Repository struct {
					Name  string `json:"name"`
					Owner struct {
						Login string `json:"login"`
					} `json:"owner"`
				} `json:"repository"`
			}
			if err := json.Unmarshal(body, &payload); err != nil {
				requestError(w, r, err)
				return
			}
			if payload.Repository.Owner.Login != "" && payload.Repository.Name != "" {
				look(payload.Repository.Owner.Login, payload.Repository.Name)
			}
		}
		w.WriteHeader(http.StatusAccepted)
	})
}
