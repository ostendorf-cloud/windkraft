// SPDX-License-Identifier: Elastic-2.0

package httpserver

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/events"
)

// defaultKeepAlive is how often the event stream sends a comment line.
const defaultKeepAlive = 20 * time.Second

// patternEvents is the route of the event stream, mounted by hand.
const patternEvents = "GET " + apiBasePath + "/events"

// eventsHandler serves the event stream: server-sent events on the bus. The
// name of an event says what changed and the data is an Event of the contract.
// A comment line keeps the connection open. The handler ends when the client
// goes, when the shutdown begins, or when the bus closes the subscription.
// There is no replay: a client reads everything again after a reconnect.
func eventsHandler(bus events.Bus, keepAlive time.Duration) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rc := http.NewResponseController(w)
		// The stream lives as long as the client: no write deadline.
		_ = rc.SetWriteDeadline(time.Time{})

		h := w.Header()
		h.Set("Content-Type", "text/event-stream")
		h.Set("Cache-Control", "no-store")
		h.Set("X-Accel-Buffering", "no")
		w.WriteHeader(http.StatusOK)
		if err := rc.Flush(); err != nil {
			return
		}

		ch := bus.Subscribe(r.Context())
		ticker := time.NewTicker(keepAlive)
		defer ticker.Stop()
		for {
			select {
			case <-r.Context().Done():
				return
			case <-ShuttingDown(r.Context()):
				return
			case <-ticker.C:
				if _, err := fmt.Fprint(w, ": keep-alive\n\n"); err != nil || rc.Flush() != nil {
					return
				}
			case e, ok := <-ch:
				if !ok {
					return
				}
				if err := writeEvent(w, e); err != nil || rc.Flush() != nil {
					return
				}
			}
		}
	})
}

// eventData is the Event schema of the contract. The generated code has no
// type for it, because the only operation that names it is mounted by hand.
type eventData struct {
	ID        uuid.UUID  `json:"id"`
	TaskID    *uuid.UUID `json:"task_id"`
	ProjectID *uuid.UUID `json:"project_id"`
}

func writeEvent(w http.ResponseWriter, e events.Event) error {
	data := eventData{ID: e.ID, TaskID: e.TaskID, ProjectID: e.ProjectID}
	raw, err := json.Marshal(data)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", e.Kind, raw)
	return err
}
