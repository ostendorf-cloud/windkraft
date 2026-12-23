// SPDX-License-Identifier: Elastic-2.0

package agent

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// WriteStatusLine stores the JSON in a file. It writes a temporary file next to it and renames it, so the
// runner never reads half a file when two runs write at once. Input that is no JSON object, or is too
// large, changes nothing. Input without usable rate_limits (absent, null or empty), such as the first line
// of a new session, does not replace a file that holds them: the file keeps the last good reading and its
// modification time, which is the time of that reading.
func WriteStatusLine(path string, raw []byte) error {
	raw = bytes.TrimSpace(raw)
	var probe map[string]json.RawMessage
	if len(raw) > maxStatusLine || json.Unmarshal(raw, &probe) != nil {
		return errors.New("the status line input is not a JSON object of at most 1 MiB")
	}
	if !hasRateLimits(probe) {
		if old, err := os.ReadFile(path); err == nil { //nolint:gosec // the path is the one the runner gave this command
			var kept map[string]json.RawMessage
			if json.Unmarshal(old, &kept) == nil && hasRateLimits(kept) {
				return nil
			}
		}
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".status-line-*")
	if err != nil {
		return fmt.Errorf("write the status line file: %w", err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write the status line file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("write the status line file: %w", err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("write the status line file: %w", err)
	}
	return nil
}

// hasRateLimits tells whether a status line JSON holds at least one window in rate_limits.
func hasRateLimits(doc map[string]json.RawMessage) bool {
	var limits map[string]json.RawMessage
	return json.Unmarshal(doc["rate_limits"], &limits) == nil && len(limits) > 0
}
