// SPDX-License-Identifier: Elastic-2.0

package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

const (
	filesPath = "/orchestrator/files"
	// fileTimeout bounds one transfer of a file, which may hold 10 MB.
	fileTimeout = 5 * time.Minute
	// MaxMessageFiles is the most files one message takes.
	MaxMessageFiles = 5
)

// rawBody is a request body that is sent as it is, as bytes.
type rawBody []byte

// Upload is a local file that is to be sent with a message.
type Upload struct {
	Name    string
	Content []byte
}

// ReadUploads reads the files of a message before anything is sent, so that one
// that cannot be sent stops all.
func ReadUploads(paths []string) ([]Upload, error) {
	if len(paths) > MaxMessageFiles {
		return nil, fmt.Errorf("%d files: a message takes at most %d", len(paths), MaxMessageFiles)
	}
	out := make([]Upload, 0, len(paths))
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil {
			return nil, fmt.Errorf("read the file: %w", err)
		}
		// A pipe or a device would block or never end.
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("%s is no regular file", path)
		}
		if info.Size() > wire.MaxFileBytes {
			return nil, fmt.Errorf("%s has %d bytes: a file takes at most %d", path, info.Size(), wire.MaxFileBytes)
		}
		content, err := os.ReadFile(path) //nolint:gosec // The person names the file to send.
		if err != nil {
			return nil, fmt.Errorf("read the file: %w", err)
		}
		if len(content) == 0 {
			return nil, fmt.Errorf("%s is empty", path)
		}
		out = append(out, Upload{Name: filepath.Base(path), Content: content})
	}
	return out, nil
}

// patient is the client with the longer limit of a transfer of a file.
func (c *Client) patient() *Client {
	slow := *c
	slow.http = &http.Client{Transport: c.http.Transport, CheckRedirect: c.http.CheckRedirect, Timeout: fileTimeout}
	return &slow
}

// PostMessageWithFiles uploads the files and then writes the message that names
// them. A file of a message that was not stored is removed after 24 hours.
func (c *Client) PostMessageWithFiles(ctx context.Context, body string, files []Upload) (gen.OrchestratorMessage, error) {
	ids := make([]uuid.UUID, 0, len(files))
	for _, f := range files {
		var out gen.OrchestratorFile
		if err := c.patient().do(ctx, http.MethodPost, filesPath, url.Values{"name": {f.Name}}, rawBody(f.Content), &out); err != nil {
			return gen.OrchestratorMessage{}, fmt.Errorf("upload %s: %w", f.Name, err)
		}
		ids = append(ids, out.Id)
	}
	req := gen.OrchestratorMessageCreate{Body: body}
	if len(ids) > 0 {
		req.FileIds = &ids
	}
	var out gen.OrchestratorMessage
	err := c.do(ctx, http.MethodPost, messagesPath, nil, req, &out)
	return out, err
}

// SaveFile downloads a file of a message into path, which must not exist yet.
// With the path - it goes to stdout.
func (c *Client) SaveFile(ctx context.Context, id uuid.UUID, path string, stdout io.Writer) error {
	// Checked first, so that nothing is downloaded for a path that is taken.
	if path != "-" {
		if _, err := os.Lstat(path); err == nil {
			return fmt.Errorf("%s exists already: nothing is overwritten", path)
		} else if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("check the path: %w", err)
		}
	}
	content, _, err := c.patient().send(ctx, http.MethodGet, filesPath+"/"+id.String(), nil, nil, wire.MaxFileBytes)
	if err != nil {
		return err
	}
	if path == "-" {
		_, err = stdout.Write(content)
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // The person names the target.
	if err != nil {
		return fmt.Errorf("create the file: %w", err)
	}
	_, err = f.Write(content)
	if err = errors.Join(err, f.Close()); err != nil {
		return fmt.Errorf("write the file: %w", err)
	}
	return nil
}

// DeleteFile removes the content of a file for good.
func (c *Client) DeleteFile(ctx context.Context, id uuid.UUID) error {
	return c.do(ctx, http.MethodDelete, filesPath+"/"+id.String(), nil, nil, nil)
}
