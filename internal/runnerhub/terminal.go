// SPDX-License-Identifier: Elastic-2.0

package runnerhub

import (
	"context"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// stateCheckInterval is how often the terminal asks the database whether the
// run ended, in case no one told the store.
const stateCheckInterval = time.Second

// endFrame is the text frame that tells the viewer the run ended.
const endFrame = `{"type":"end"}`

// ServeTerminal answers the read-only terminal websocket of a run. The router
// mounts it for GET /api/v1/runs/{run_id}/terminal behind the session check and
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

	h.stream(ctx, ws, runID, offset, isLive(state.State), clientGone)
}

func isLive(state string) bool { return state == "starting" || state == "running" }

// stream sends the recording from offset, then every new chunk, then the end
// frame once the run ended and everything was sent.
func (h *Handlers) stream(ctx context.Context, ws *websocket.Conn, runID uuid.UUID, offset int64, live bool, clientGone <-chan struct{}) {
	changed, stop := h.store.Watch(runID)
	defer stop()
	ticker := time.NewTicker(stateCheckInterval)
	defer ticker.Stop()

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
		case <-ticker.C:
			if st, err := h.q.GetRunState(ctx, runID); err == nil && !isLive(st.State) {
				live = false
			}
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
