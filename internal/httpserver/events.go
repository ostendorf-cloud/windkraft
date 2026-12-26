// SPDX-License-Identifier: Elastic-2.0

package httpserver

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/auth"

	"github.com/ostendorf-cloud/windkraft/internal/events"
)

// defaultKeepAlive is how often the event stream sends a comment line.
const defaultKeepAlive = 20 * time.Second

// writeDeadline is how long one write to the stream may take.
const writeDeadline = 10 * time.Second

// defaultStreamsPerUser is how many event streams one user may keep open.
const defaultStreamsPerUser = 20

// patternEvents is the route of the event stream, mounted by hand.
const patternEvents = "GET " + apiBasePath + "/events"

// eventsHandler serves the event stream: server-sent events on the bus. The
// name of an event says what changed and the data is an Event of the contract.
// A comment line keeps the connection open. The handler ends when the client
// goes, when the shutdown begins, when the bus closes the subscription, or when
// the sign-in of the request is gone, which it checks before each comment line.
// There is no replay: a client reads everything again after each connection.
func eventsHandler(bus events.Bus, keepAlive time.Duration, perUser int) http.Handler {
	streams := &streamCounter{open: map[uuid.UUID]int{}, limit: perUser}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, _ := auth.UserFrom(r.Context())
		if !streams.acquire(user.ID) {
			e := *ErrRateLimited
			e.Title = "Too many open event streams"
			WriteProblem(w, r, &e)
			return
		}
		defer streams.release(user.ID)

		rc := http.NewResponseController(w)
		// Every write has a deadline: a client that stops reading must not hold
		// the stream for ever. The stream itself lives as long as the client.
		write := func(f func() error) error {
			_ = rc.SetWriteDeadline(time.Now().Add(writeDeadline))
			if err := f(); err != nil {
				return err
			}
			return rc.Flush()
		}

		// Subscribe before the headers go out: a client that sees the stream open
		// must not miss an event after that.
		ch := bus.Subscribe(r.Context())

		h := w.Header()
		h.Set("Content-Type", "text/event-stream")
		h.Set("Cache-Control", "no-store")
		h.Set("X-Accel-Buffering", "no")
		w.WriteHeader(http.StatusOK)
		if err := write(func() error { return nil }); err != nil {
			return
		}

		ticker := time.NewTicker(keepAlive)
		defer ticker.Stop()
		for {
			select {
			case <-r.Context().Done():
				return
			case <-ShuttingDown(r.Context()):
				return
			case <-ticker.C:
				if auth.SignInGone(r.Context()) {
					return
				}
				if err := write(func() error { _, err := fmt.Fprint(w, ": keep-alive\n\n"); return err }); err != nil {
					return
				}
			case e, ok := <-ch:
				if !ok {
					return
				}
				if e.UserID != nil && *e.UserID != user.ID {
					continue
				}
				if err := write(func() error { return writeEvent(w, e) }); err != nil {
					return
				}
			}
		}
	})
}

// streamCounter limits the open event streams per user.
type streamCounter struct {
	mu    sync.Mutex
	open  map[uuid.UUID]int
	limit int
}

func (c *streamCounter) acquire(id uuid.UUID) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.limit > 0 && c.open[id] >= c.limit {
		return false
	}
	c.open[id]++
	return true
}

func (c *streamCounter) release(id uuid.UUID) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.open[id]--; c.open[id] <= 0 {
		delete(c.open, id)
	}
}

func writeEvent(w http.ResponseWriter, e events.Event) error {
	data := gen.Event{Id: e.ID, TaskId: e.TaskID, ProjectId: e.ProjectID}
	raw, err := json.Marshal(data)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", e.Kind, raw)
	return err
}
