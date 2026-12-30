// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

// Only a private copy of the exact bytes inspected by the helper may reach gh.
func copyPicture(root *os.Root, dir string, picture wire.PublicationPicture) (string, bool) {
	const limit = 10 << 20
	if !strings.HasSuffix(picture.Name, ".png") || strings.ContainsAny(picture.Name+picture.Caption, "#\r\n") || strings.TrimSpace(picture.Caption) == "" {
		return "", false
	}
	dest, err := workspace.SafeJoin(dir, picture.Name)
	if err != nil {
		return "", false
	}
	info, err := root.Lstat(picture.Name)
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return "", false
	}
	file, err := root.Open(picture.Name)
	if err != nil {
		return "", false
	}
	defer func() { _ = file.Close() }()
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || len(data) > limit || !bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")) || fmt.Sprintf("%x", sha256.Sum256(data)) != picture.SHA256 {
		return "", false
	}
	if err := os.WriteFile(dest, data, 0o600); err != nil {
		return "", false
	}
	return dest, true
}

func (p publisher) pictureComments(ctx context.Context) (string, bool) {
	raw, err := p.github(ctx, false, "api", fmt.Sprintf("repos/%s/issues/%d/comments?per_page=100", p.repo.Slug(), p.expected))
	var comments []struct{ Body string }
	if err != nil || json.Unmarshal([]byte(raw), &comments) != nil || comments == nil || len(comments) >= 100 {
		return "", false
	}
	var text strings.Builder
	for _, c := range comments {
		text.WriteString(c.Body)
		text.WriteByte('\n')
	}
	return text.String(), true
}

func (p publisher) attachPictures(ctx context.Context, ws *workspace.Workspace, pr publicationPR) string {
	const omitted = " Pictures omitted because their content or publication could not be verified."
	if len(p.input.Attachments) == 0 {
		return ""
	}
	p.expected = pr.Number
	comments, ok := p.pictureComments(ctx)
	if !ok {
		return omitted
	}
	task, err := ws.TaskDir(p.start.TaskID)
	if err != nil {
		return omitted
	}
	dir := filepath.Join(task, "pictures")
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return omitted
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return omitted
	}
	defer func() { _ = root.Close() }()
	staging, err := os.MkdirTemp(ws.Root(), "publication-")
	if err != nil {
		return omitted
	}
	defer func() { _ = os.RemoveAll(staging) }()
	var body, args, markers []string
	for _, picture := range p.input.Attachments {
		marker := "<!-- windkraft-picture:" + picture.SHA256 + " -->"
		if strings.Contains(comments, marker) {
			continue
		}
		name, ok := copyPicture(root, staging, picture)
		if !ok {
			return omitted
		}
		if strings.Contains(comments, picture.Name) {
			body = append(body, "Replaces the earlier "+picture.Name+".")
		}
		body = append(body, picture.Caption+" "+marker)
		args = append(args, "--attach", name+"#"+picture.Caption)
		markers = append(markers, marker)
	}
	if len(args) == 0 {
		return " Pictures already posted."
	}
	args = append([]string{"pr", "comment", pr.URL, "--body", strings.Join(body, "\n")}, args...)
	if _, err := p.github(ctx, true, args...); err != nil {
		// A failed upload may still have posted a comment. Never repeat it blindly.
		current, ok := p.pictureComments(ctx)
		if !ok {
			return omitted
		}
		for _, marker := range markers {
			if !strings.Contains(current, marker) {
				return omitted
			}
		}
	}
	return " Posted the inspected pictures."
}
