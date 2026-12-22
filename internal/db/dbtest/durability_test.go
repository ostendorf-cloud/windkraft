// SPDX-License-Identifier: Elastic-2.0

package dbtest

import (
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestDurabilityIsOff(t *testing.T) {
	t.Parallel()
	if os.Getenv(urlVariable) != "" {
		t.Skip("a server from outside keeps its settings")
	}
	ctx := t.Context()
	url := New(t)

	// A reload reaches the server a moment after the statement returned, and a
	// new session starts with what the server holds then.
	deadline := time.Now().Add(10 * time.Second)
	for _, setting := range []string{"fsync", "synchronous_commit", "full_page_writes"} {
		for {
			conn, err := pgx.Connect(ctx, url)
			if err != nil {
				t.Fatal(err)
			}
			var got string
			err = conn.QueryRow(ctx, "SHOW "+setting).Scan(&got)
			_ = conn.Close(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if got == "off" {
				break
			}
			if time.Now().After(deadline) {
				t.Errorf("%s = %s, want off", setting, got)
				break
			}
			<-time.After(20 * time.Millisecond)
		}
	}
}
