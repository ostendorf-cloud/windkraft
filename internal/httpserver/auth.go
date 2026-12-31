// SPDX-License-Identifier: Elastic-2.0

package httpserver

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/token"
)

const (
	pathLogin    = "GET /v1/auth/github/login"
	pathCallback = "GET /v1/auth/github/callback"
	pathInstance = "GET /v1/instance"
	// The script of a command is public and holds no secret. The enrollment checks the token of
	// the command itself.
	pathHostInstall = "GET /v1/host-install"
	pathHostEnroll  = "POST /v1/host-enrollments"
	// patternRunnerConnect is the pattern the websocket of the runner gets
	// when it is mounted.
	patternRunnerConnect = "GET " + runnerConnectPath
	// patternReportUsage is the one route of the token of a computer that
	// reports usage, and its operation refuses every other credential.
	patternReportUsage = "POST " + apiBasePath + "/usage/external-requests"

	// loginRateLimit is the number of requests per minute and client address
	// the two login routes accept.
	loginRateLimit  = 30
	loginRateWindow = time.Minute
)

// keyRequest holds the request in the context of an operation.
const keyRequest ctxKey = 100

// ErrUnauthenticated is the answer to a request without a valid session.
var ErrUnauthenticated = problem.ErrUnauthenticated

// ErrSessionRequired is the answer to a call with an API token to an operation
// only a session may call.
var ErrSessionRequired = problem.ErrSessionRequired

// ErrRateLimited is the answer to a client that sends too many requests.
var ErrRateLimited = &Error{Code: gen.RateLimited, Title: "Too many requests"}

// SessionAuthenticator finds the user of a session cookie.
type SessionAuthenticator interface {
	// Authenticate returns auth.ErrUnauthenticated for a token that is not valid.
	Authenticate(ctx context.Context, token string) (auth.User, uuid.UUID, error)
	// CheckSession is Authenticate for a connection that is open already: it
	// does not count as use of the session.
	CheckSession(ctx context.Context, token string) error
	SessionCookieName() string
}

// TokenAuthenticator finds the user of a personal API token.
type TokenAuthenticator interface {
	// AuthenticateToken returns auth.ErrUnauthenticated for a token that is not
	// valid. It also returns the token metadata.
	AuthenticateToken(ctx context.Context, token string) (auth.User, auth.APIToken, error)
	// CheckToken is AuthenticateToken for a connection that is open already: it
	// does not count as use of the token.
	CheckToken(ctx context.Context, token string) error
}

// RunnerAuthenticator checks the bearer token of a runner. The route
// /v1/runner/connect is exempt from the session and is guarded by this
// check alone: when the route is mounted without one, every request to it is
// answered 401.
type RunnerAuthenticator interface {
	// AuthenticateRunner returns auth.ErrUnauthenticated for a token that is not
	// valid, a problem to be answered as it is, or any other error for a fault
	// of the server. It returns the request to hand on, which may carry what it
	// found in its context.
	AuthenticateRunner(r *http.Request) (*http.Request, error)
}

// RunReadAuthenticator checks the read token of an agent run.
type RunReadAuthenticator interface {
	// AuthenticateRunRead returns the ID of the live run the bearer token of
	// the request belongs to, and whether it is a turn of the orchestrator,
	// which reads more.
	AuthenticateRunRead(r *http.Request) (uuid.UUID, bool, error)
}

// UsageReporterAuthenticator finds the computer of the token that reports usage.
type UsageReporterAuthenticator interface {
	// AuthenticateUsageReporter returns auth.ErrUnauthenticated for a token
	// that is not valid.
	AuthenticateUsageReporter(ctx context.Context, token string) (auth.UsageReporter, error)
}

// hasReporterToken reports whether an Authorization header holds a bearer token
// with the prefix of a computer that reports usage.
func hasReporterToken(header string) bool {
	scheme, tok, ok := strings.Cut(header, " ")
	return ok && strings.EqualFold(scheme, "Bearer") && strings.HasPrefix(tok, token.ReporterPrefix)
}

// serveReporter answers a request with the token of a computer that reports
// usage: its one route and nothing else. The token is checked first, so a client
// without a valid one learns nothing about the routes.
func serveReporter(w http.ResponseWriter, r *http.Request, next http.Handler, reporters UsageReporterAuthenticator, header, pattern string) {
	if reporters == nil {
		WriteProblem(w, r, ErrUnauthenticated)
		return
	}
	_, value, _ := strings.Cut(header, " ")
	reporter, err := reporters.AuthenticateUsageReporter(r.Context(), value)
	switch {
	case errors.Is(err, auth.ErrUnauthenticated):
		WriteProblem(w, r, ErrUnauthenticated)
		return
	case err != nil:
		WriteProblem(w, r, ErrInternal.WithCause(err))
		return
	}
	if pattern != patternReportUsage {
		WriteProblem(w, r, ErrForbidden)
		return
	}
	next.ServeHTTP(w, r.WithContext(auth.WithUsageReporter(r.Context(), reporter)))
}

// runReadRoutes lists the routes a read token of a run may use, by the pattern
// the router matched. A route that is not here is closed to the token, also a
// route added later.
var runReadRoutes = map[string]bool{
	"GET " + apiBasePath + "/priority-groups":                            true,
	"GET " + apiBasePath + "/decisions":                                  true,
	"GET " + apiBasePath + "/decisions/{decision_id}":                    true,
	"GET " + apiBasePath + "/projects/{project_id}/concept":              true,
	"GET " + apiBasePath + "/projects":                                   true,
	"GET " + apiBasePath + "/projects/{project_id}":                      true,
	"GET " + apiBasePath + "/projects/{project_id}/board":                true,
	"GET " + apiBasePath + "/releases":                                   true,
	"GET " + apiBasePath + "/projects/{project_id}/releases":             true,
	"GET " + apiBasePath + "/projects/{project_id}/releases/{release}":   true,
	"GET " + apiBasePath + "/workflows":                                  true,
	"GET " + apiBasePath + "/workflows/{workflow_id}":                    true,
	"GET " + apiBasePath + "/workflows/{workflow_id}/export":             true,
	"GET " + apiBasePath + "/workflows/{workflow_id}/revisions/{number}": true,
	"GET " + apiBasePath + "/runners":                                    true,
	"GET " + apiBasePath + "/runners/{runner_id}":                        true,
	"GET " + apiBasePath + "/tasks":                                      true,
	"GET " + apiBasePath + "/tasks/similar":                              true,
	"GET " + apiBasePath + "/tasks/{task_id}":                            true,
	"GET " + apiBasePath + "/tasks/{task_id}/comments":                   true,
	"GET " + apiBasePath + "/inbox":                                      true,
	"GET " + apiBasePath + "/sessions":                                   true,
	"GET " + apiBasePath + "/sessions/{session_id}":                      true,
	"GET " + apiBasePath + "/scheduler":                                  true,
}

// hasRunReadToken reports whether an Authorization header holds a bearer token
// with the prefix of the read token of a run.
func hasRunReadToken(header string) bool {
	scheme, tok, ok := strings.Cut(header, " ")
	return ok && strings.EqualFold(scheme, "Bearer") && strings.HasPrefix(tok, token.ReadPrefix)
}

// exemptFromSession lists the routes that need no session. Everything else
// under /v1 does, also a path no route matches.
var exemptFromSession = map[string]bool{
	pathLogin:    true,
	pathCallback: true,
	// The sign-in page shows the label. The answer is constant and touches no
	// database, so it has no rate limit either.
	pathInstance:    true,
	pathHostInstall: true,
	pathHostEnroll:  true,
}

// protected reports whether a request needs a session or a runner token, by
// the pattern the router matched.
func protected(pattern, path string) bool {
	if pattern == "unmatched" {
		return strings.HasPrefix(path, apiBasePath+"/")
	}
	// A pattern without a method is the path itself: it counts as protected.
	p := pattern
	if _, rest, ok := strings.Cut(pattern, " "); ok {
		p = rest
	}
	return strings.HasPrefix(p, apiBasePath+"/")
}

// sessionMiddleware requires a session or a bearer token for every route under
// /v1 except the list above and the runner connection, and puts the user into
// the context. A request with an Authorization header is checked as a token
// alone and never falls back to the cookie. Personal tokens have fixed access.
// The read token of an agent run has no user and reads the
// listed routes only. The runner connection is checked by runner instead.
func sessionMiddleware(sessions SessionAuthenticator, tokens TokenAuthenticator, reporters UsageReporterAuthenticator, runner RunnerAuthenticator, runRead RunReadAuthenticator, orch Orchestrator, route func(*http.Request) string) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			pattern := route(r)
			if !protected(pattern, r.URL.Path) {
				next.ServeHTTP(w, r)
				return
			}
			w.Header().Set("Cache-Control", "no-store")
			if exemptFromSession[pattern] || isHookPattern(pattern) {
				next.ServeHTTP(w, r)
				return
			}

			if pattern == patternRunnerConnect || (pattern == "unmatched" && r.URL.Path == runnerConnectPath) {
				switch {
				case runner != nil:
					next2, err := runner.AuthenticateRunner(r)
					var pe *Error
					switch {
					case err == nil:
						r = next2
					case errors.As(err, &pe):
						// A problem of its own, like the rate limit, is answered as it is.
						WriteProblem(w, r, err)
						return
					case errors.Is(err, auth.ErrUnauthenticated):
						WriteProblem(w, r, ErrUnauthenticated.WithCause(err))
						return
					default:
						WriteProblem(w, r, ErrInternal.WithCause(err))
						return
					}
				case pattern == patternRunnerConnect:
					// Mounted without a check: fail closed.
					WriteProblem(w, r, ErrUnauthenticated)
					return
				}
				next.ServeHTTP(w, r)
				return
			}

			// Every other credential goes its own way, also on the route of this
			// token: its operation then finds no computer and refuses.
			if header := r.Header.Get("Authorization"); hasReporterToken(header) {
				serveReporter(w, r, next, reporters, header, pattern)
				return
			}

			if header := r.Header.Get("Authorization"); header != "" {
				if hasOrchestratorToken(header) {
					serveOrchestrator(w, r, next, orch, header, pattern)
					return
				}
				if hasRunReadToken(header) {
					serveRunRead(w, r, next, runRead, pattern)
					return
				}
				user, personal, err := authenticateBearer(r.Context(), tokens, header)
				switch {
				case errors.Is(err, auth.ErrUnauthenticated):
					WriteProblem(w, r, ErrUnauthenticated)
					return
				case err != nil:
					WriteProblem(w, r, ErrInternal.WithCause(err))
					return
				}
				if denied := tokenAccess(personal.Access, r.Method, pattern); denied != nil {
					WriteProblem(w, r, denied)
					return
				}
				ctx := auth.WithAPIToken(auth.WithUser(r.Context(), user), personal)
				_, value, _ := strings.Cut(header, " ")
				ctx = withSignInCheck(ctx, func(ctx context.Context) error { return tokens.CheckToken(ctx, value) })
				next.ServeHTTP(w, r.WithContext(ctx))
				return
			}

			var sessionToken string
			if c, err := r.Cookie(sessions.SessionCookieName()); err == nil {
				sessionToken = c.Value
			}
			user, sessionID, err := sessions.Authenticate(r.Context(), sessionToken)
			switch {
			case errors.Is(err, auth.ErrUnauthenticated):
				WriteProblem(w, r, ErrUnauthenticated)
				return
			case err != nil:
				WriteProblem(w, r, ErrInternal.WithCause(err))
				return
			}
			ctx := auth.WithSessionID(auth.WithUser(r.Context(), user), sessionID)
			ctx = withSignInCheck(ctx, func(ctx context.Context) error { return sessions.CheckSession(ctx, sessionToken) })
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// signInCheckTimeout is how long one repeated check of a sign-in may take.
const signInCheckTimeout = 5 * time.Second

// withSignInCheck hands an open connection the way to ask whether its sign-in
// ended. Only auth.ErrUnauthenticated says so: a check that fails for another
// reason, like a database that is away for a moment, keeps the connection.
func withSignInCheck(ctx context.Context, check func(context.Context) error) context.Context {
	return auth.WithSignInGone(ctx, func(ctx context.Context) bool {
		checkCtx, cancel := context.WithTimeout(ctx, signInCheckTimeout)
		defer cancel()
		err := check(checkCtx)
		switch {
		case errors.Is(err, auth.ErrUnauthenticated):
			return true
		case err != nil && ctx.Err() == nil:
			loggerFrom(ctx).WarnContext(ctx, "check of the sign-in of an open connection failed", "error", err)
		}
		return false
	})
}

// serveRunRead answers a request with the read token of an agent run: no user,
// GET and HEAD of the listed routes only. The token is checked first, so a
// client without a valid one learns nothing about the list.
func serveRunRead(w http.ResponseWriter, r *http.Request, next http.Handler, runRead RunReadAuthenticator, pattern string) {
	if runRead == nil {
		WriteProblem(w, r, ErrUnauthenticated)
		return
	}
	runID, turn, err := runRead.AuthenticateRunRead(r)
	var pe *Error
	switch {
	case err == nil:
	case errors.As(err, &pe):
		WriteProblem(w, r, err)
		return
	case errors.Is(err, auth.ErrUnauthenticated):
		WriteProblem(w, r, ErrUnauthenticated.WithCause(err))
		return
	default:
		WriteProblem(w, r, ErrInternal.WithCause(err))
		return
	}
	// A route for persons says so to every token.
	if orchestratorPersonRoutes[pattern] {
		WriteProblem(w, r, ErrSessionRequired)
		return
	}
	routes := runReadRoutes
	if turn {
		routes = orchestratorTurnReadRoutes
	}
	if (r.Method != http.MethodGet && r.Method != http.MethodHead) || !routes[pattern] {
		WriteProblem(w, r, ErrForbidden)
		return
	}
	next.ServeHTTP(w, r.WithContext(auth.WithRunID(r.Context(), runID)))
}

// authenticateBearer checks the Authorization header of a request as a
// personal API token. Every other form of the header, a token of a runner
// included, is refused.
func authenticateBearer(ctx context.Context, tokens TokenAuthenticator, header string) (auth.User, auth.APIToken, error) {
	scheme, value, ok := strings.Cut(header, " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || !auth.IsAPIToken(value) || tokens == nil {
		return auth.User{}, auth.APIToken{}, auth.ErrUnauthenticated
	}
	return tokens.AuthenticateToken(ctx, value)
}

// rateLimitMiddleware limits the two login routes per client address.
func rateLimitMiddleware(l *auth.Limiter, ipHeader string, route func(*http.Request) string) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if pattern := route(r); pattern == pathLogin || pattern == pathCallback {
				if ok, wait := l.Allow(clientKey(r, ipHeader)); !ok {
					e := *ErrRateLimited
					secs := max(1, int(wait/time.Second)+1)
					e.Header = http.Header{"Retry-After": {strconv.Itoa(secs)}}
					WriteProblem(w, r, &e)
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

func clientKey(r *http.Request, header string) string { return auth.ClientKey(r, header) }

// withRequest hands the request to the operations, which the generated
// interface does not.
func withRequest(f gen.StrictHandlerFunc, _ string) gen.StrictHandlerFunc {
	return func(ctx context.Context, w http.ResponseWriter, r *http.Request, request any) (any, error) {
		return f(context.WithValue(ctx, keyRequest, r), w, r, request)
	}
}

func requestFrom(ctx context.Context) *http.Request {
	r, _ := ctx.Value(keyRequest).(*http.Request)
	return r
}

// redirectResponse answers the two login operations: a 302 with cookies.
type redirectResponse struct {
	location string
	cookies  []*http.Cookie
}

func (p redirectResponse) write(w http.ResponseWriter) error {
	for _, c := range p.cookies {
		http.SetCookie(w, c)
	}
	w.Header().Set("Location", p.location)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusFound)
	return nil
}

func (p redirectResponse) VisitStartGithubLoginResponse(w http.ResponseWriter) error {
	return p.write(w)
}

func (p redirectResponse) VisitFinishGithubLoginResponse(w http.ResponseWriter) error {
	return p.write(w)
}

// logoutResponse answers a sign-out: 204 and the cookie removed.
type logoutResponse struct{ cookie *http.Cookie }

func (p logoutResponse) VisitLogoutResponse(w http.ResponseWriter) error {
	http.SetCookie(w, p.cookie)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// StartGithubLogin redirects the browser to GitHub.
func (s Server) StartGithubLogin(ctx context.Context, req gen.StartGithubLoginRequestObject) (gen.StartGithubLoginResponseObject, error) {
	if s.Auth == nil {
		return nil, ErrNotImplemented
	}
	var returnTo string
	if req.Params.ReturnTo != nil {
		returnTo = *req.Params.ReturnTo
	}
	if _, err := auth.CleanReturnTo(returnTo); err != nil {
		e := *ErrValidation
		e.Fields = []gen.FieldError{{Field: "return_to", Code: gen.InvalidFormat}}
		return nil, &e
	}
	res, err := s.Auth.StartLogin(ctx, returnTo)
	if err != nil {
		return nil, ErrInternal.WithCause(err)
	}
	cookies := []*http.Cookie{res.Cookie}
	if r := requestFrom(ctx); r != nil {
		// Many abandoned sign-ins: remove their cookies before the new one.
		cookies = append(s.Auth.StaleLoginCookies(r.Cookies()), cookies...)
	}
	return redirectResponse{location: res.Location, cookies: cookies}, nil
}

// FinishGithubLogin completes the sign-in. Every outcome is a redirect to the
// web app, never an error page of the API.
func (s Server) FinishGithubLogin(ctx context.Context, req gen.FinishGithubLoginRequestObject) (gen.FinishGithubLoginResponseObject, error) {
	if s.Auth == nil {
		return nil, ErrNotImplemented
	}
	in := auth.FinishInput{
		Code:          deref(req.Params.Code),
		State:         deref(req.Params.State),
		ProviderError: deref(req.Params.Error),
	}
	if r := requestFrom(ctx); r != nil {
		if in.State != "" {
			if c, err := r.Cookie(s.Auth.LoginCookieName(in.State)); err == nil {
				in.LoginCookie = c.Value
			}
		}
		if c, err := r.Cookie(s.Auth.SessionCookieName()); err == nil {
			in.SessionToken = c.Value
		}
	}
	res := s.Auth.FinishLogin(ctx, in)
	if res.Code != "" {
		// The reason and the cause hold no secret and no login name.
		lvl := slog.LevelWarn
		switch {
		case clientGone(ctx, res.Err):
			lvl = slog.LevelInfo
		case res.Code == auth.CodeInternal:
			lvl = slog.LevelError
		}
		attrs := []any{"code", res.Code, "reason", res.Reason}
		if res.Err != nil {
			attrs = append(attrs, "error", res.Err.Error())
		}
		loggerFrom(ctx).Log(ctx, lvl, "sign-in failed", attrs...)
	}
	return redirectResponse{location: res.Location, cookies: res.Cookies}, nil
}

// Logout deletes the session and clears the cookie.
func (s Server) Logout(ctx context.Context, _ gen.LogoutRequestObject) (gen.LogoutResponseObject, error) {
	if s.Auth == nil {
		return nil, ErrNotImplemented
	}
	id, ok := auth.SessionIDFrom(ctx)
	if !ok {
		// A token has no session to end.
		return nil, ErrSessionRequired
	}
	if err := s.Auth.Logout(ctx, id); err != nil {
		return nil, ErrInternal.WithCause(err)
	}
	return logoutResponse{cookie: s.Auth.ClearSessionCookie()}, nil
}

// GetMe returns the user of the session.
func (s Server) GetMe(ctx context.Context, _ gen.GetMeRequestObject) (gen.GetMeResponseObject, error) {
	if s.Auth == nil {
		return nil, ErrNotImplemented
	}
	u, ok := auth.UserFrom(ctx)
	if !ok {
		return nil, ErrUnauthenticated
	}
	me := gen.GetMe200JSONResponse{Id: u.ID, GithubLogin: u.Login, Name: u.Name, AvatarUrl: u.AvatarURL}
	if version := strings.TrimSpace(s.ServerVersion); version != "" {
		me.ServerVersion = &version
	}
	return me, nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
