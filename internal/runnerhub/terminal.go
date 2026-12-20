// SPDX-License-Identifier: Elastic-2.0

package runnerhub

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// stateCheckInterval is how often the one poller of a run asks the database
// whether the run ended, in case no one told the store.
const stateCheckInterval = 2 * time.Second

// MaxViewers is how many people may watch the terminal of one run at once.
const MaxViewers = 20

var errTooManyViewers = &problem.Error{Code: gen.RateLimited, Title: "Too many viewers of this run"}

// The limits of the input of a person to a run that waits: ten frames a second with a
// burst of twenty, for all viewers of the run together.
const (
	inputRate  = 10
	inputBurst = 20
)

// bucket is a token bucket.
type bucket struct {
	mu     sync.Mutex
	tokens float64
	last   time.Time
}

func newBucket(now time.Time) *bucket { return &bucket{tokens: inputBurst, last: now} }

// allow takes one token when there is one.
func (b *bucket) allow(now time.Time) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.tokens = min(inputBurst, b.tokens+now.Sub(b.last).Seconds()*inputRate)
	b.last = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

// runWatch is what the handlers hold of a run that people watch.
type runWatch struct {
	viewers int
	stop    context.CancelFunc
	// input limits the frames of all viewers of the run.
	input *bucket
}

// join counts a viewer of a live run. The first viewer starts the poll that
// tells the store when the run ended, one per run however many watch. The
// returned function removes the viewer and ends the poll with the last one.
// The run's input limit is returned too.
func (h *Handlers) join(ctx context.Context, runID uuid.UUID) (limit *bucket, leave func(), err error) {
	h.watchMu.Lock()
	defer h.watchMu.Unlock()
	w := h.watching[runID]
	if w == nil {
		// The poll belongs to the run, not to the first viewer.
		pollCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
		w = &runWatch{stop: cancel, input: newBucket(time.Now())}
		h.watching[runID] = w
		go h.pollEnd(pollCtx, runID)
	}
	if w.viewers >= MaxViewers {
		return nil, nil, errTooManyViewers
	}
	w.viewers++
	return w.input, func() {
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
		writeError(w, problem.ErrInternal)
		return
	}

	live := isLive(state.State)
	var limit *bucket
	if live {
		var leave func()
		limit, leave, err = h.join(r.Context(), runID)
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

	// The terminal is read only, except for the input of a person to a run that waits
	// for input at start. Other frames of the client are read and thrown away, which also
	// lets the library see the close frame of the client.
	ws.SetReadLimit(1 << 10)
	clientGone := make(chan struct{})
	go func() {
		defer close(clientGone)
		for {
			typ, data, err := ws.Read(ctx)
			if err != nil {
				return
			}
			if typ == websocket.MessageText {
				h.onClientFrame(ctx, ws, runID, limit, data)
			}
		}
	}()

	h.stream(ctx, ws, runID, offset, live, clientGone)
}

// Reasons of an input_refused frame.
const (
	refusedNotWaiting  = "not_waiting"
	refusedTooLarge    = "too_large"
	refusedRateLimited = "rate_limited"
)

// onClientFrame handles a text frame of a viewer. Only {"type":"input"} counts: its data
// goes to the agent when the run waits for input, is small enough and within the
// rate limit of the run. A frame that is refused is answered and changes nothing.
func (h *Handlers) onClientFrame(ctx context.Context, ws *websocket.Conn, runID uuid.UUID, limit *bucket, raw []byte) {
	var f struct {
		Type string `json:"type"`
		Data string `json:"data"`
	}
	if json.Unmarshal(raw, &f) != nil || f.Type != "input" {
		return
	}
	refuse := func(reason string) {
		wctx, cancel := context.WithTimeout(ctx, writeTimeout)
		defer cancel()
		_ = ws.Write(wctx, websocket.MessageText, []byte(`{"type":"input_refused","reason":"`+reason+`"}`))
	}
	switch {
	case len(f.Data) == 0:
		return
	case len(f.Data) > wire.MaxInput:
		refuse(refusedTooLarge)
		return
	case limit == nil:
		refuse(refusedNotWaiting) // the run is over
		return
	case !limit.allow(time.Now()):
		refuse(refusedRateLimited)
		return
	}
	run, err := h.q.GetRunWaiting(ctx, runID)
	if err != nil || run.Waiting == nil || !*run.Waiting || h.input == nil {
		refuse(refusedNotWaiting)
		return
	}
	// The data is what a person typed: it is never logged.
	if err := h.input.SendInput(ctx, run.RunnerID, runID, []byte(f.Data)); err != nil {
		refuse(refusedNotWaiting)
	}
}

func isLive(state string) bool { return state == "starting" || state == "running" }

// stream sends the recording from offset, then every new chunk, then the end
// frame once the run ended and everything was sent.
func (h *Handlers) stream(ctx context.Context, ws *websocket.Conn, runID uuid.UUID, offset int64, live bool, clientGone <-chan struct{}) {
	changed, stop := h.store.Watch(runID)
	defer stop()
	buf := make([]byte, wire.MaxOutputPayload)
	for {
		// Learn about the end before the last read, so no byte is lost between them.
		ended := !live || h.store.Ended(runID)
		sent, err := h.sendFrom(ctx, ws, runID, offset, buf)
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
		}
	}
}

// sendFrom sends the stored bytes from offset in binary frames of at most 64 KiB
// and returns how many it sent.
func (h *Handlers) sendFrom(ctx context.Context, ws *websocket.Conn, runID uuid.UUID, offset int64, buf []byte) (int64, error) {
	rd, n, err := h.store.Reader(runID, offset)
	if err != nil {
		return 0, err
	}
	defer func() { _ = rd.Close() }()
	var sent int64
	for sent < n {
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
