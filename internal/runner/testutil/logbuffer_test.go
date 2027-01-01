// SPDX-License-Identifier: Elastic-2.0

package testutil_test

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
)

func TestLogBuffer(t *testing.T) {
	t.Parallel()
	var logs testutil.LogBuffer
	if logs.String() != "" {
		t.Fatal("new log contains text")
	}
	var workers sync.WaitGroup
	var want []string
	for i := range 64 {
		record := fmt.Sprintf("record-%02d", i)
		want = append(want, record)
		workers.Go(func() {
			line := []byte(record + "\n")
			if n, err := logs.Write(line); err != nil || n != len(line) {
				t.Errorf("wrote %d of %d bytes: %v", n, len(line), err)
			}
			if !strings.HasSuffix(logs.String(), "\n") {
				t.Error("incomplete record")
			}
		})
	}
	workers.Wait()
	got := strings.Split(strings.TrimSuffix(logs.String(), "\n"), "\n")
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("records = %q, want %q", got, want)
	}
}
