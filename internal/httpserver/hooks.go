// SPDX-License-Identifier: Elastic-2.0

package httpserver

import (
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/incoming"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
)

// The webhooks of the sources. They need no session: the signature is the
// proof. The router mounts them by hand, and the session and the origin check
// let them pass by their pattern.
const (
	patternGitHubHook = "POST " + apiBasePath + "/hooks/github"
	patternLinearHook = "POST " + apiBasePath + "/hooks/linear"

	// maxHookBody is the largest body of a webhook.
	maxHookBody = 1 << 20
	// hookRateLimit is how many deliveries one client address may send per minute.
	hookRateLimit  = 600
	hookRateWindow = time.Minute
)

func isHookPattern(p string) bool {
	return p == patternGitHubHook || p == patternLinearHook || p == PatternGitHubChecksWebhook
}

// hookRoutes returns the routes of the webhooks. A hook of a kind without
// credentials answers 404.
func hookRoutes(svc *incoming.Service, l *auth.Limiter, ipHeader string) []Route {
	return []Route{
		{Pattern: patternGitHubHook, Handler: hookHandler(svc, incoming.KindGitHub, l, ipHeader)},
		{Pattern: patternLinearHook, Handler: hookHandler(svc, incoming.KindLinear, l, ipHeader)},
	}
}

func hookHandler(svc *incoming.Service, kind string, l *auth.Limiter, ipHeader string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		adapter, on := svc.Adapter(kind)
		if !on {
			WriteProblem(w, r, ErrNotFound)
			return
		}
		if ok, wait := l.Allow(kind + "|" + clientKey(r, ipHeader)); !ok {
			e := *ErrRateLimited
			e.Header = http.Header{"Retry-After": {strconv.Itoa(max(1, int(wait/time.Second)+1))}}
			WriteProblem(w, r, &e)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxHookBody))
		if err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				WriteProblem(w, r, ErrPayloadTooLarge)
				return
			}
			WriteProblem(w, r, problem.Invalid(problem.Field("body", gen.InvalidFormat)))
			return
		}
		// The signature is checked before the body is parsed.
		if err := adapter.Verify(r, body); err != nil {
			svc.Observe(kind, "unauthorized")
			WriteProblem(w, r, ErrUnauthenticated.WithCause(err))
			return
		}
		issues, err := adapter.Parse(r.Header, body)
		if err != nil {
			svc.Observe(kind, "error")
			WriteProblem(w, r, problem.Invalid(problem.Field("body", gen.InvalidFormat)))
			return
		}
		if len(issues) == 0 {
			svc.Observe(kind, "ignored")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if err := svc.Ingest(r.Context(), kind, issues); err != nil {
			// Linear sends a failed delivery again, on GitHub a person has to. The
			// reconcile job finds an open issue either way.
			WriteProblem(w, r, ErrInternal.WithCause(err))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}
