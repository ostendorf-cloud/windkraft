// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"context"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
)

// smallPoolEnv is a server with the smallest pool that serve accepts.
func smallPoolEnv(t *testing.T) *schedEnv {
	t.Helper()
	dsn, err := url.Parse(dbtest.NewMigrated(t))
	if err != nil {
		t.Fatal(err)
	}
	q := dsn.Query()
	q.Set("pool_max_conns", "2")
	dsn.RawQuery = q.Encode()
	hub, clk := newFakeHub(), newClock()
	return &schedEnv{env: newEnvOn(t, dsn.String(), hub, clk.Now, nil, nil, nil), hub: hub, clock: clk}
}

func TestAPassNeedsTwoConnections(t *testing.T) {
	t.Parallel()
	e := smallPoolEnv(t)
	project := e.project("shop", e.workflow("flow", "build").Id)
	e.runnerOf("r1", "a", 1, true)
	e.started(project.Id)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	if err := e.svc.Tick(ctx); err != nil || len(e.hub.starts) != 1 {
		t.Errorf("Tick = %v, starts = %d, want 1", err, len(e.hub.starts))
	}
}

// A pass of the scheduler holds the other connection.
func TestANewAccountNeedsOneConnection(t *testing.T) {
	t.Parallel()
	e := smallPoolEnv(t)
	conn, err := e.pool.Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	done := make(chan int, 1)
	go func() {
		done <- e.do(http.MethodPost, "/provider-accounts", map[string]any{
			"name": "work", "family": "anthropic", "billing": "subscription", "reserve_percent": 0, "public_projects": true,
		}).Code
	}()
	select {
	case code := <-done:
		if code != http.StatusCreated {
			t.Errorf("status = %d, want 201", code)
		}
	case <-time.After(10 * time.Second):
		t.Error("the new account waits for a second connection")
		conn.Release()
		<-done
	}
}
