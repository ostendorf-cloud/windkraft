// SPDX-License-Identifier: Elastic-2.0

package runnerhub

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// stateCheckInterval is how often the one poller of a run asks the database
// whether the run ended, in case no one told the store.
const stateCheckInterval = 2 * time.Second

// defaultSignInCheckInterval is how often an open terminal checks that the
// sign-in that opened it still holds.
const defaultSignInCheckInterval = 20 * time.Second

var errSignInGone = errors.New("the sign-in ended")

// MaxViewers is how many people may watch the terminal of one run at once.
const MaxViewers = 20

var errTooManyViewers = &problem.Error{Code: gen.RateLimited, Title: "Too many viewers of this run"}

// runWatch is what the handlers hold of a run that people watch.
type runWatch struct {
	viewers int
	stop    context.CancelFunc
}

// join counts a viewer of a live run. The first viewer starts the poll that
// tells the store when the run ended, one per run however many watch. The
// returned function removes the viewer and ends the poll with the last one.
func (h *Handlers) join(ctx context.Context, runID uuid.UUID) (leave func(), err error) {
	h.watchMu.Lock()
	defer h.watchMu.Unlock()
	w := h.watching[runID]
	if w == nil {
		// The poll belongs to the run, not to the first viewer.
		pollCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
		w = &runWatch{stop: cancel}
		h.watching[runID] = w
		go h.pollEnd(pollCtx, runID)
	}
	if w.viewers >= MaxViewers {
		return nil, errTooManyViewers
	}
	w.viewers++
	return func() {
		h.watchMu.Lock()
		defer h.watchMu.Unlock()
		w.viewers--
		if w.viewers == 0 {
			w.stop()
			if h.watching[runID] == w {
				delete(h.watching, runID)
			}
		}
	}, nil
}

// pollEnd asks the database now and then whether a run ended and tells the
// store when it did.
func (h *Handlers) pollEnd(ctx context.Context, runID uuid.UUID) {
	ticker := time.NewTicker(stateCheckInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-h.shutdown:
			return
		case <-ticker.C:
			if st, err := h.q.GetRunState(ctx, runID); err == nil && !isLive(st.State) {
				h.store.End(runID)
				return
			}
		}
	}
}

// endFrame is the text frame that tells the viewer the run ended.
const endFrame = `{"type":"end"}`

// ServeTerminal answers the read-only terminal websocket of a run. The router
// mounts it for GET /v1/runs/{run_id}/terminal behind the session check and
// the Origin rule.
func (h *Handlers) ServeTerminal() http.Handler {
	return http.HandlerFunc(h.serveTerminal)
}

func (h *Handlers) serveTerminal(w http.ResponseWriter, r *http.Request) {
	if h.store == nil {
		writeError(w, problem.ErrNotImplemented)
		return
	}
	runID, err := uuid.Parse(r.PathValue("run_id"))
	if err != nil {
		writeError(w, problem.Invalid(problem.Field("run_id", gen.InvalidFormat)))
		return
	}
	var offset int64
	if raw := r.URL.Query().Get("offset"); raw != "" {
		offset, err = strconv.ParseInt(raw, 10, 64)
		if err != nil || offset < 0 {
			writeError(w, problem.Invalid(problem.Field("offset", gen.InvalidFormat)))
			return
		}
	}
	state, err := h.q.GetRunState(r.Context(), runID)
	if db.IsNoRows(err) {
		writeError(w, problem.ErrNotFound)
		return
	}
	if err != nil {
		problem.Record(r.Context(), problem.ErrInternal.WithCause(err))
		writeError(w, problem.ErrInternal)
		return
	}

	live := isLive(state.State)
	if live {
		leave, err := h.join(r.Context(), runID)
		if err != nil {
			writeError(w, err)
			return
		}
		defer leave()
	}

	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		OriginPatterns:  h.origins,
		CompressionMode: websocket.CompressionDisabled,
	})
	if err != nil {
		return // Accept has answered.
	}
	defer func() { _ = ws.CloseNow() }()
	ctx := r.Context()

	// The terminal is read only. Frames of the client are read and thrown away,
	// which also lets the library see the close frame of the client.
	ws.SetReadLimit(1 << 10)
	clientGone := make(chan struct{})
	go func() {
		defer close(clientGone)
		for {
			if _, _, err := ws.Read(ctx); err != nil {
				return
			}
		}
	}()

	h.stream(ctx, ws, runID, offset, live, clientGone)
}

func isLive(state string) bool { return state == "starting" || state == "running" }

// stream sends the recording from offset, then every new chunk, then the end
// frame once the run ended and everything was sent. It closes the connection,
// without an end frame, when the sign-in of the request is gone.
func (h *Handlers) stream(ctx context.Context, ws *websocket.Conn, runID uuid.UUID, offset int64, live bool, clientGone <-chan struct{}) {
	changed, stop := h.store.Watch(runID)
	defer stop()
	buf := make([]byte, wire.MaxOutputPayload)
	signIn := time.NewTicker(h.signInEvery)
	defer signIn.Stop()
	for {
		// Learn about the end before the last read, so no byte is lost between them.
		ended := !live || h.store.Ended(runID)
		sent, err := h.sendFrom(ctx, ws, runID, offset, buf, signIn.C)
		if errors.Is(err, errSignInGone) {
			closeSignInGone(ws)
			return
		}
		if err != nil {
			return
		}
		offset += sent
		if sent > 0 {
			continue
		}
		if ended {
			wctx, cancel := context.WithTimeout(ctx, writeTimeout)
			_ = ws.Write(wctx, websocket.MessageText, []byte(endFrame))
			cancel()
			_ = ws.Close(websocket.StatusNormalClosure, "the run ended")
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-clientGone:
			return
		case <-h.shutdown:
			_ = ws.Close(websocket.StatusGoingAway, "the server is shutting down")
			return
		case <-changed:
		case <-signIn.C:
			if auth.SignInGone(ctx) {
				closeSignInGone(ws)
				return
			}
		}
	}
}

func closeSignInGone(ws *websocket.Conn) {
	_ = ws.Close(websocket.StatusPolicyViolation, errSignInGone.Error())
}

// sendFrom sends the stored bytes from offset in binary frames of at most 64 KiB
// and returns how many it sent. One call can send a whole recording, so it
// checks the sign-in before a chunk when check is due, and returns
// errSignInGone when it is gone.
func (h *Handlers) sendFrom(ctx context.Context, ws *websocket.Conn, runID uuid.UUID, offset int64, buf []byte, check <-chan time.Time) (int64, error) {
	rd, n, err := h.store.Reader(runID, offset)
	if err != nil {
		return 0, err
	}
	defer func() { _ = rd.Close() }()
	var sent int64
	for sent < n {
		select {
		case <-check:
			if auth.SignInGone(ctx) {
				return sent, errSignInGone
			}
		default:
		}
		k, err := io.ReadFull(rd, buf[:min(int64(len(buf)), n-sent)])
		if k > 0 {
			wctx, cancel := context.WithTimeout(ctx, writeTimeout)
			werr := ws.Write(wctx, websocket.MessageBinary, buf[:k])
			cancel()
			if werr != nil {
				return sent, werr
			}
			sent += int64(k)
		}
		if err != nil {
			break
		}
	}
	return sent, nil
}
