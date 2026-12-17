// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"
	"unicode/utf8"

	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// readResult reads the result file of a run. The agent controls that file, so
// it must be a regular file, never a link or a pipe, and small enough. It
// returns the raw text when the file is there, and whether it is JSON with an
// outcome. A missing file is no error: the server fails the run.
func readResult(path string) (raw *string, valid bool, err error) {
	st, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("look at the result file: %w", err)
	}
	if !st.Mode().IsRegular() {
		return nil, false, errors.New("the result file is not a regular file")
	}
	if st.Size() > wire.MaxResultSize {
		return nil, false, errors.New("the result file is larger than 1 MiB")
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0) //nolint:gosec // the path is built by workspace.SafeJoin and checked above
	if err != nil {
		return nil, false, fmt.Errorf("open the result file: %w", err)
	}
	defer func() { _ = f.Close() }()
	if fst, err := f.Stat(); err != nil || !fst.Mode().IsRegular() || fst.Size() > wire.MaxResultSize {
		return nil, false, errors.New("the result file is not a regular file of at most 1 MiB")
	}
	data, err := io.ReadAll(io.LimitReader(f, wire.MaxResultSize+1))
	if err != nil {
		return nil, false, fmt.Errorf("read the result file: %w", err)
	}
	if len(data) > wire.MaxResultSize {
		return nil, false, errors.New("the result file is larger than 1 MiB")
	}
	if !utf8.Valid(data) {
		return nil, false, errors.New("the result file is not valid UTF-8")
	}
	text := string(data)
	var head struct {
		Outcome string `json:"outcome"`
	}
	if json.Unmarshal(data, &head) == nil && head.Outcome != "" {
		return &text, true, nil
	}
	return &text, false, nil
}
