// SPDX-License-Identifier: Elastic-2.0

package runnerhub

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/page"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/usage"
	"github.com/ostendorf-cloud/windkraft/internal/usagestore"
)

// RunStopper stops a run on behalf of a person. The engine implements it:
// it marks the intent and calls Hub.StopRun.
type RunStopper interface {
	StopRunByUser(ctx context.Context, runID uuid.UUID) error
}

// HandlerOptions are the inputs of the handlers.
type HandlerOptions struct {
	Pool *pgxpool.Pool
	// Store holds the recordings. Without it the recording operations answer 501.
	Store *Store
	// Stopper stops runs. Without it stopRun answers 501.
	Stopper RunStopper
	// AllowedOrigins are the origins of the web app, for the terminal websocket.
	AllowedOrigins []string
	// Shutdown is closed when the server begins to shut down.
	Shutdown <-chan struct{}
	// SignInCheckInterval is how often an open terminal checks that its sign-in
	// still holds. The default is 20 seconds.
	SignInCheckInterval time.Duration
}

// Handlers implements the session and run operations of the contract and the
// terminal websocket.
type Handlers struct {
	pool     *pgxpool.Pool
	q        *sqlcgen.Queries
	store    *Store
	stopper  RunStopper
	origins  []string
	shutdown <-chan struct{}
	// signInEvery is how often a terminal checks its sign-in.
	signInEvery time.Duration

	watchMu  sync.Mutex
	watching map[uuid.UUID]*runWatch
}

// NewHandlers builds the handlers.
func NewHandlers(o HandlerOptions) *Handlers {
	if o.SignInCheckInterval <= 0 {
		o.SignInCheckInterval = defaultSignInCheckInterval
	}
	return &Handlers{
		pool: o.Pool, q: sqlcgen.New(o.Pool), store: o.Store, stopper: o.Stopper,
		origins: OriginPatterns(o.AllowedOrigins), shutdown: o.Shutdown, signInEvery: o.SignInCheckInterval, watching: map[uuid.UUID]*runWatch{},
	}
}

func runToAPI(r sqlcgen.Run, provider string) gen.Run {
	var failure *gen.RunFailure
	if r.Failure != nil {
		f := gen.RunFailure(*r.Failure)
		failure = &f
	}
	var exit *int
	if r.ExitCode != nil {
		e := int(*r.ExitCode)
		exit = &e
	}
	timing := gen.RunTokenCheckUnavailable
	if r.RunStopTokens != nil && (r.UsageRequests != nil || r.EndedAt == nil && (r.UsageEnabled == nil || *r.UsageEnabled)) {
		switch provider {
		case "claude":
			timing = gen.RunTokenCheckCompletion
			if r.UsageEnabled != nil && *r.UsageEnabled || r.WarningTokensUsed != nil || r.StoppedByTokenLimit {
				timing = gen.RunTokenCheckLive
			}
		case "codex", "antigravity":
			timing = gen.RunTokenCheckCompletion
		}
	}
	var weight *int64
	if r.UsageRequests != nil {
		n := usage.StoredWeight(r.UsageInputTokens, r.UsageCacheCreationTokens, r.UsageCacheReadTokens, r.UsageOutputTokens)
		weight = &n
	}
	crossed := func(limit *int64) bool { return weight != nil && limit != nil && *limit > 0 && *weight >= *limit }
	warning, stop := r.WarningTokensUsed != nil || crossed(r.RunWarningTokens), crossed(r.RunStopTokens)
	return gen.Run{
		CommandOutputChars: int32Of(r.CommandOutputChars), RunWarningTokens: r.RunWarningTokens, RunStopTokens: r.RunStopTokens,
		TaskLimitTokens: r.TaskLimitTokens,
		WeightedTokens:  weight, WarningTokensUsed: r.WarningTokensUsed, WarningReached: &warning, StopReached: &stop,
		StoppedByTokenLimit: &r.StoppedByTokenLimit,
		TokenCheck:          &timing,
		Id:                  r.ID, SessionId: r.SessionID, Attempt: int(r.Attempt), State: gen.RunState(r.State),
		Outcome: r.Outcome, Failure: failure, FailureDetail: r.FailureDetail, ExitCode: exit,
		Cols: int(r.Cols), Rows: int(r.Rows), RecordingSize: r.RecordingSize,
		StartedAt: r.StartedAt, EndedAt: r.EndedAt, CreatedAt: r.CreatedAt,
		SkillsRepositoryUrl: r.SkillsRepositoryUrl, SkillsCommit: r.SkillsCommit,
		WorkflowId: r.WorkflowID, WorkflowRevision: int32Of(r.WorkflowRevision), Release: r.Release, RulesHash: r.RulesHash,
		Usage:      runUsage(r),
		BriefBytes: r.BriefBytes, Plugins: runPlugins(r.Plugins), Skills: runSkills(r.Skills),
	}
}

// runPlugins maps the stored plugins of a run: nil is unknown, an empty list is none.
func runPlugins(data []byte) *[]gen.RunPlugin {
	if data == nil {
		return nil
	}
	out := []gen.RunPlugin{}
	if err := json.Unmarshal(data, &out); err != nil {
		return nil // Only the server writes the column.
	}
	return &out
}

func runSkills(names []string) *[]string {
	if names == nil {
		return nil
	}
	return &names
}

// int32Of returns a nullable number of the database as one of the contract.
func int32Of(n *int32) *int {
	if n == nil {
		return nil
	}
	v := int(*n)
	return &v
}

// runUsage maps the sums of a run. It returns nil for a run without usage.
func runUsage(r sqlcgen.Run) *gen.RunUsage {
	if r.UsageRequests == nil {
		return nil
	}
	n := func(p *int64) int64 {
		if p == nil {
			return 0
		}
		return *p
	}
	models := r.UsageModels
	if models == nil {
		models = []string{}
	}
	var cacheShare *float64
	if share, ok := usagestore.CacheShare(n(r.UsageInputTokens), n(r.UsageCacheReadTokens), n(r.UsageCacheCreationTokens)); ok {
		cacheShare = &share
	}
	return &gen.RunUsage{
		Requests: *r.UsageRequests, CostedRequests: n(r.UsageCostedRequests), EstimatedRequests: n(r.UsageEstimatedRequests),
		InputTokens: n(r.UsageInputTokens), OutputTokens: n(r.UsageOutputTokens),
		CacheReadTokens: n(r.UsageCacheReadTokens), CacheCreationTokens: n(r.UsageCacheCreationTokens),
		CacheShare: cacheShare, CostUsd: float64(n(r.UsageCostMicros)) / 1e6, Models: models, Approximate: true,
	}
}

type sessionRow struct {
	ID             uuid.UUID
	TaskID         *uuid.UUID
	TaskNumber     *int64
	TaskTitle      *string
	MessageID      *uuid.UUID
	OpinionRoundID *uuid.UUID
	// OrchestratorTurnID is set for a turn of the orchestrator.
	OrchestratorTurnID *uuid.UUID
	// UsageReviewID is set for the run of a usage review.
	UsageReviewID *uuid.UUID
	StepKey       string
	StepName      string
	RunnerID      uuid.UUID
	RunnerName    string
	Account       string
	AgentType     string
	Model         string
	Thinking      string
	Ended         bool
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

func sessionToAPI(s sessionRow, runs []gen.Run, projects []gen.SessionProject) gen.Session {
	if runs == nil {
		runs = []gen.Run{}
	}
	if projects == nil {
		projects = []gen.SessionProject{}
	}
	return gen.Session{
		Id: s.ID, TaskId: s.TaskID, TaskNumber: intOf(s.TaskNumber), TaskTitle: s.TaskTitle,
		MessageId: s.MessageID, OpinionRoundId: s.OpinionRoundID, OrchestratorTurnId: s.OrchestratorTurnID, UsageReviewId: s.UsageReviewID, Projects: projects,
		StepKey: s.StepKey, StepName: s.StepName, RunnerId: s.RunnerID, RunnerName: s.RunnerName, Account: s.Account,
		AgentType: gen.AgentType(s.AgentType), Model: s.Model, Thinking: s.Thinking, Runs: runs, Ended: s.Ended,
		CreatedAt: s.CreatedAt, UpdatedAt: s.UpdatedAt,
	}
}

func intOf(p *int64) *int {
	if p == nil {
		return nil
	}
	n := int(*p)
	return &n
}

// runsOf loads the runs of sessions, grouped by session, oldest first.
func (h *Handlers) runsOf(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID][]gen.Run, error) {
	rows, err := h.q.ListRunsOfSessions(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("list runs: %w", err)
	}
	out := make(map[uuid.UUID][]gen.Run, len(ids))
	for _, r := range rows {
		out[r.SessionID] = append(out[r.SessionID], runToAPI(sqlcgen.Run{
			ID: r.ID, SessionID: r.SessionID, Attempt: r.Attempt, State: r.State, Outcome: r.Outcome,
			Failure: r.Failure, FailureDetail: r.FailureDetail, ExitCode: r.ExitCode, Cols: r.Cols, Rows: r.Rows,
			RecordingSize: r.RecordingSize, StartedAt: r.StartedAt, EndedAt: r.EndedAt, CreatedAt: r.CreatedAt,
			UsageRequests: r.UsageRequests, UsageCostedRequests: r.UsageCostedRequests, UsageInputTokens: r.UsageInputTokens,
			UsageOutputTokens: r.UsageOutputTokens, UsageCacheReadTokens: r.UsageCacheReadTokens,
			UsageCacheCreationTokens: r.UsageCacheCreationTokens, UsageCostMicros: r.UsageCostMicros, UsageEstimatedRequests: r.UsageEstimatedRequests, UsageModels: r.UsageModels,
			BriefBytes: r.BriefBytes, Plugins: r.Plugins, Skills: r.Skills,
			SkillsRepositoryUrl: r.SkillsRepositoryUrl, SkillsCommit: r.SkillsCommit,
			WorkflowID: r.WorkflowID, WorkflowRevision: r.WorkflowRevision, Release: r.Release, RulesHash: r.RulesHash,
			CommandOutputChars: r.CommandOutputChars, RunWarningTokens: r.RunWarningTokens, RunStopTokens: r.RunStopTokens,
			UsageEnabled: r.UsageEnabled, TaskLimitTokens: r.TaskLimitTokens, WarningTokensUsed: r.WarningTokensUsed,
			StoppedByTokenLimit: r.StoppedByTokenLimit,
		}, r.AgentType))
	}
	return out, nil
}

// projectsOf loads the projects of sessions, grouped by session, by name.
func (h *Handlers) projectsOf(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID][]gen.SessionProject, error) {
	rows, err := h.q.ListProjectsOfSessions(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("list projects of sessions: %w", err)
	}
	out := make(map[uuid.UUID][]gen.SessionProject, len(ids))
	for _, r := range rows {
		out[r.SessionID] = append(out[r.SessionID], gen.SessionProject{Id: r.ProjectID, Name: r.Name})
	}
	return out, nil
}

// sessionCursor orders by the time of the last change, newest first: the
// cursor holds the time and the ID of the last session of a page.
func sessionCursor(s sqlcgen.ListSessionsRow) page.Cursor {
	return page.Cursor{Name: s.UpdatedAt.UTC().Format(time.RFC3339Nano), ID: s.ID}
}

// ListSessions returns a page of sessions, most recently active first.
func (h *Handlers) ListSessions(ctx context.Context, req gen.ListSessionsRequestObject) (gen.ListSessionsResponseObject, error) {
	cursor, err := page.Decode(req.Params.Cursor)
	if err != nil {
		return nil, err
	}
	size := page.Size(req.Params.Limit)
	p := sqlcgen.ListSessionsParams{PageSize: page.Fetch(size)}
	if req.Params.Cursor != nil && *req.Params.Cursor != "" {
		t, err := time.Parse(time.RFC3339Nano, cursor.Name)
		if err != nil {
			return nil, problem.Invalid(problem.Field("cursor", gen.InvalidFormat))
		}
		p.HasCursor, p.AfterTime, p.AfterID = true, t, cursor.ID
	}
	if req.Params.TaskId != nil {
		p.TaskID = *req.Params.TaskId
	}
	if req.Params.RunnerId != nil {
		p.RunnerID = *req.Params.RunnerId
	}
	if req.Params.Running != nil {
		p.OnlyRunning = *req.Params.Running
	}
	if req.Params.ProjectId != nil {
		p.ProjectID = *req.Params.ProjectId
	}
	rows, err := h.q.ListSessions(ctx, p)
	if err != nil {
		return nil, fmt.Errorf("list sessions: %w", err)
	}
	rows, next := page.Cut(rows, size, sessionCursor)
	ids := make([]uuid.UUID, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.ID)
	}
	runs, err := h.runsOf(ctx, ids)
	if err != nil {
		return nil, err
	}
	projects, err := h.projectsOf(ctx, ids)
	if err != nil {
		return nil, err
	}
	items := make([]gen.Session, 0, len(rows))
	for _, r := range rows {
		items = append(items, sessionToAPI(sessionRow(r), runs[r.ID], projects[r.ID]))
	}
	return gen.ListSessions200JSONResponse{Items: items, NextCursor: next}, nil
}

// GetSession returns one session with its runs.
func (h *Handlers) GetSession(ctx context.Context, req gen.GetSessionRequestObject) (gen.GetSessionResponseObject, error) {
	row, err := h.q.GetSessionWithTask(ctx, req.SessionId)
	if db.IsNoRows(err) {
		return nil, problem.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get session: %w", err)
	}
	runs, err := h.runsOf(ctx, []uuid.UUID{row.ID})
	if err != nil {
		return nil, err
	}
	projects, err := h.projectsOf(ctx, []uuid.UUID{row.ID})
	if err != nil {
		return nil, err
	}
	return gen.GetSession200JSONResponse(sessionToAPI(sessionRow(row), runs[row.ID], projects[row.ID])), nil
}

func (h *Handlers) getRun(ctx context.Context, id uuid.UUID) (gen.Run, error) {
	row, err := h.q.GetRun(ctx, id)
	if db.IsNoRows(err) {
		return gen.Run{}, problem.ErrNotFound
	}
	if err != nil {
		return gen.Run{}, fmt.Errorf("get run: %w", err)
	}
	return runToAPI(sqlcgen.Run{
		ID: row.ID, SessionID: row.SessionID, Attempt: row.Attempt, State: row.State, Outcome: row.Outcome,
		Failure: row.Failure, FailureDetail: row.FailureDetail, ExitCode: row.ExitCode, Cols: row.Cols, Rows: row.Rows,
		RecordingSize: row.RecordingSize, StartedAt: row.StartedAt, EndedAt: row.EndedAt, CreatedAt: row.CreatedAt,
		UsageRequests: row.UsageRequests, UsageCostedRequests: row.UsageCostedRequests, UsageInputTokens: row.UsageInputTokens,
		UsageOutputTokens: row.UsageOutputTokens, UsageCacheReadTokens: row.UsageCacheReadTokens,
		UsageCacheCreationTokens: row.UsageCacheCreationTokens, UsageCostMicros: row.UsageCostMicros, UsageEstimatedRequests: row.UsageEstimatedRequests, UsageModels: row.UsageModels,
		BriefBytes: row.BriefBytes, Plugins: row.Plugins, Skills: row.Skills,
		SkillsRepositoryUrl: row.SkillsRepositoryUrl, SkillsCommit: row.SkillsCommit,
		WorkflowID: row.WorkflowID, WorkflowRevision: row.WorkflowRevision, Release: row.Release, RulesHash: row.RulesHash,
		CommandOutputChars: row.CommandOutputChars, RunWarningTokens: row.RunWarningTokens, RunStopTokens: row.RunStopTokens,
		UsageEnabled: row.UsageEnabled, TaskLimitTokens: row.TaskLimitTokens, WarningTokensUsed: row.WarningTokensUsed,
		StoppedByTokenLimit: row.StoppedByTokenLimit,
	}, row.AgentType), nil
}

// Run returns one run.
func (h *Handlers) Run(ctx context.Context, id uuid.UUID) (gen.Run, error) { return h.getRun(ctx, id) }

// StopRun asks the engine to stop a run and returns the run.
func (h *Handlers) StopRun(ctx context.Context, req gen.StopRunRequestObject) (gen.StopRunResponseObject, error) {
	if h.stopper == nil {
		return nil, problem.ErrNotImplemented
	}
	if _, err := h.getRun(ctx, req.RunId); err != nil {
		return nil, err
	}
	if err := h.stopper.StopRunByUser(ctx, req.RunId); err != nil {
		return nil, err
	}
	run, err := h.getRun(ctx, req.RunId)
	if err != nil {
		return nil, err
	}
	return gen.StopRun200JSONResponse(run), nil
}

// GetRunRecording returns the stored terminal bytes of a run from an offset.
func (h *Handlers) GetRunRecording(ctx context.Context, req gen.GetRunRecordingRequestObject) (gen.GetRunRecordingResponseObject, error) {
	// What a turn read of the conversation stays between it and the people.
	if auth.IsOrchestrator(ctx) {
		turn, err := h.ofATurn(ctx, req.RunId)
		if err != nil {
			return nil, err
		}
		if turn {
			return nil, problem.ErrForbidden
		}
	}
	if h.store == nil {
		return nil, problem.ErrNotImplemented
	}
	run, err := h.getRun(ctx, req.RunId)
	if err != nil {
		return nil, err
	}
	var offset int64
	if req.Params.Offset != nil {
		offset = *req.Params.Offset
	}
	if _, err := h.q.GetRecording(ctx, req.RunId); db.IsNoRows(err) && run.RecordingSize > 0 {
		return nil, problem.ErrNotFound // The retention deleted it.
	} else if err != nil && !db.IsNoRows(err) {
		return nil, fmt.Errorf("get recording: %w", err)
	}
	// The header is what the server holds, which a client can read.
	total, err := h.store.Held(req.RunId, run.RecordingSize)
	if err != nil {
		return nil, fmt.Errorf("read recording size: %w", err)
	}
	body, n, err := h.store.Reader(req.RunId, offset)
	if err != nil {
		return nil, fmt.Errorf("open recording: %w", err)
	}
	return recordingResponse{body: body, length: n, size: total}, nil
}

// ofATurn reports whether a run is one of a turn of the orchestrator.
func (h *Handlers) ofATurn(ctx context.Context, id uuid.UUID) (bool, error) {
	run, err := h.getRun(ctx, id)
	if err != nil {
		return false, err
	}
	session, err := h.q.GetSessionWithTask(ctx, run.SessionId)
	if err != nil {
		return false, fmt.Errorf("read the session of the run: %w", err)
	}
	return session.OrchestratorTurnID != nil, nil
}

// downloadWindow is how long a client may take to read one chunk of a
// download. The deadline moves with every chunk, so a large recording needs
// no fixed time and a stalled client does not hold the connection.
const downloadWindow = 30 * time.Second

// recordingResponse sends the bytes of a recording and moves the write
// deadline with the progress.
type recordingResponse struct {
	body   io.ReadCloser
	length int64
	size   int64
}

func (p recordingResponse) VisitGetRunRecordingResponse(w http.ResponseWriter) error {
	defer func() { _ = p.body.Close() }()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", fmt.Sprint(p.length))
	w.Header().Set("X-Recording-Size", fmt.Sprint(p.size))
	w.WriteHeader(http.StatusOK)

	rc := http.NewResponseController(w)
	buf := make([]byte, 64<<10)
	for {
		n, err := p.body.Read(buf)
		if n > 0 {
			_ = rc.SetWriteDeadline(time.Now().Add(downloadWindow)) // Not every writer has one.
			if _, werr := w.Write(buf[:n]); werr != nil {
				return werr
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}
