// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

const (
	fileTries = 3
	// filesTimeout bounds the download of all files of a start. The server gives
	// up a start after 10 minutes.
	filesTimeout = 5 * time.Minute
)

// errFileGone is a file the server does not give this run: a person removed it.
var errFileGone = errors.New("the server has no such file for this run")

// fetchFiles downloads the files of a turn into the folder files of dir, where
// the agent starts. A file that is gone is left out. Any other lasting failure
// is returned, so the run ends before the agent starts.
func (r *Runner) fetchFiles(ctx context.Context, log *slog.Logger, f *wire.Start, dir string) error {
	if len(f.Files) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, filesTimeout)
	defer cancel()
	folder := filepath.Join(dir, wire.FileDir)
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return fmt.Errorf("create the folder of the files: %w", err)
	}
	// The files are written through the folder, so none lands outside it.
	root, err := os.OpenRoot(folder)
	if err != nil {
		return fmt.Errorf("open the folder of the files: %w", err)
	}
	defer func() { _ = root.Close() }()
	base, err := downloadBase(r.o.ServerURL)
	if err != nil {
		return err
	}
	for _, file := range f.Files {
		// The frame was validated: the name is made of the ID and a known type.
		address := base + "/v1/runner/runs/" + f.RunID.String() + "/files/" + file.ID.String()
		content, err := r.downloadFile(ctx, address, file.Size)
		if errors.Is(err, errFileGone) {
			log.Warn("a file of the turn is gone", "file_id", file.ID)
			continue
		}
		if err != nil {
			return fmt.Errorf("download the file %s: %w", file.ID, err)
		}
		if err := root.WriteFile(wire.FileName(file.ID, file.MediaType), content, 0o600); err != nil {
			return fmt.Errorf("write the file %s: %w", file.ID, err)
		}
	}
	return nil
}

// downloadBase is the server URL for a download. A runner also takes the schemes
// of its connection, ws and wss, which an HTTP client does not.
func downloadBase(server string) (string, error) {
	u, err := url.Parse(server)
	if err != nil {
		return "", fmt.Errorf("parse the server URL: %w", err)
	}
	switch u.Scheme {
	case "wss":
		u.Scheme = "https"
	case "ws":
		u.Scheme = "http"
	}
	return strings.TrimRight(u.String(), "/"), nil
}

func (r *Runner) downloadFile(ctx context.Context, address string, size int64) ([]byte, error) {
	var last error
	for try := range fileTries {
		if try > 0 {
			select {
			case <-ctx.Done():
				return nil, errors.Join(ctx.Err(), last)
			case <-time.After(r.o.FileRetry):
			}
		}
		content, err := r.getFile(ctx, address, size)
		if err == nil || errors.Is(err, errFileGone) {
			return content, err
		}
		last = err
	}
	return nil, last
}

func (r *Runner) getFile(ctx context.Context, address string, size int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, errorWithoutURL(err)
	}
	req.Header.Set("Authorization", "Bearer "+r.o.Token.Reveal())
	// The client follows no redirect: the token reaches the configured server only.
	resp, err := noRedirectClient.Do(req)
	if err != nil {
		return nil, errorWithoutURL(err)
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return nil, errFileGone
	default:
		return nil, fmt.Errorf("HTTP status %d", resp.StatusCode)
	}
	content, err := io.ReadAll(io.LimitReader(resp.Body, size+1))
	if err != nil {
		return nil, errorWithoutURL(err)
	}
	if int64(len(content)) != size {
		return nil, fmt.Errorf("the content has not the %d bytes the start names", size)
	}
	return content, nil
}
