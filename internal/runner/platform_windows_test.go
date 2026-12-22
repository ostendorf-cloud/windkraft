// SPDX-License-Identifier: Elastic-2.0

//go:build windows

package runner

import (
	"strings"
	"testing"
)

func TestPlatformProblemNamesTheGuide(t *testing.T) {
	t.Parallel()
	err := PlatformProblem()
	if err == nil {
		t.Fatal("PlatformProblem is nil on Windows")
	}
	const guide = "https://docs.windkraft.dev/guides/run-a-runner-on-windows"
	if !strings.HasSuffix(err.Error(), guide) {
		t.Fatalf("the message does not end with the guide address: %q", err)
	}
}
