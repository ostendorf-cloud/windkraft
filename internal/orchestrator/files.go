// SPDX-License-Identifier: Elastic-2.0

package orchestrator

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"mime"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// maxFileNameChars is how much of the name of a file is kept.
const maxFileNameChars = 200

// mediaType takes the type of a file from its content, never from its name or a
// header. It returns an empty string for a content that is not supported.
func mediaType(content []byte) string {
	switch {
	case bytes.HasPrefix(content, []byte("\x89PNG\r\n\x1a\n")):
		return wire.MediaPNG
	case bytes.HasPrefix(content, []byte("\xff\xd8\xff")):
		return wire.MediaJPEG
	case len(content) >= 12 && string(content[:4]) == "RIFF" && string(content[8:12]) == "WEBP":
		return wire.MediaWebP
	case bytes.HasPrefix(content, []byte("%PDF-")):
		return wire.MediaPDF
	case utf8.Valid(content) && bytes.IndexByte(content, 0) < 0:
		return wire.MediaText
	}
	return ""
}

// fileName keeps the last part of a name, without control characters.
func fileName(name string) string {
	name = strings.ToValidUTF8(name, "")
	name = name[strings.LastIndexAny(name, `/\`)+1:]
	name = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, name))
	if runes := []rune(name); len(runes) > maxFileNameChars {
		name = string(runes[:maxFileNameChars])
	}
	return name
}

// UploadOrchestratorFile stores a file that a message can name afterwards.
func (h *Handlers) UploadOrchestratorFile(ctx context.Context, req gen.UploadOrchestratorFileRequestObject) (gen.UploadOrchestratorFileResponseObject, error) {
	u, ok := auth.UserFrom(ctx)
	if !ok {
		return nil, problem.ErrSessionRequired
	}
	name := fileName(req.Params.Name)
	if name == "" {
		return nil, problem.Invalid(problem.Field("name", gen.Required))
	}
	// The router limits the body. The limit here holds for every other caller.
	content, err := io.ReadAll(io.LimitReader(req.Body, wire.MaxFileBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read the file: %w", err)
	}
	switch {
	case len(content) == 0:
		return nil, problem.Invalid(problem.Field("body", gen.Required))
	case len(content) > wire.MaxFileBytes:
		return nil, problem.ErrPayloadTooLarge
	}
	media := mediaType(content)
	if media == "" {
		return nil, problem.Invalid(problem.Field("body", gen.UnsupportedFileType))
	}
	row, err := sqlcgen.New(h.gate.svc.Pool()).InsertOrchestratorFile(ctx, sqlcgen.InsertOrchestratorFileParams{
		UserID: u.ID, Name: name, MediaType: media, Size: int64(len(content)), Content: content,
	})
	if err != nil {
		return nil, fmt.Errorf("store the file: %w", err)
	}
	return gen.UploadOrchestratorFile201JSONResponse{
		Id: row.ID, Name: name, MediaType: media, Size: int64(len(content)), CreatedAt: row.CreatedAt,
	}, nil
}

// GetOrchestratorFile returns the content of a file of a message, as a download
// so that a browser does not run it.
func (h *Handlers) GetOrchestratorFile(ctx context.Context, req gen.GetOrchestratorFileRequestObject) (gen.GetOrchestratorFileResponseObject, error) {
	row, err := sqlcgen.New(h.gate.svc.Pool()).GetOrchestratorFileContent(ctx, req.FileId)
	if db.IsNoRows(err) {
		return nil, problem.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("read the file: %w", err)
	}
	disposition := mime.FormatMediaType("attachment", map[string]string{"filename": row.Name})
	if disposition == "" {
		disposition = "attachment"
	}
	return gen.GetOrchestratorFile200ApplicationoctetStreamResponse{
		Body: bytes.NewReader(row.Content), ContentLength: int64(len(row.Content)),
		Headers: gen.GetOrchestratorFile200ResponseHeaders{ContentDisposition: &disposition},
	}, nil
}

// DeleteOrchestratorFile removes the content of a sent file, or all of a file
// that no message took. Deleting what is gone already changes nothing.
func (h *Handlers) DeleteOrchestratorFile(ctx context.Context, req gen.DeleteOrchestratorFileRequestObject) (gen.DeleteOrchestratorFileResponseObject, error) {
	if _, ok := auth.UserFrom(ctx); !ok {
		return nil, problem.ErrSessionRequired
	}
	err := h.gate.svc.Do(ctx, func(tx *engine.Tx) error {
		q := tx.Queries()
		// First the unsent row: a message that takes it meanwhile holds its lock,
		// and then the removal below finds it sent.
		n, err := q.DeleteUnsentOrchestratorFile(ctx, req.FileId)
		if err != nil {
			return fmt.Errorf("delete the file: %w", err)
		}
		if n > 0 {
			return nil
		}
		now := h.gate.svc.Now()
		message, err := q.RemoveOrchestratorFile(ctx, sqlcgen.RemoveOrchestratorFileParams{ID: req.FileId, RemovedAt: &now})
		if db.IsNoRows(err) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("remove the content of the file: %w", err)
		}
		tx.Publish(events.Event{Kind: events.KindOrchestrator, ID: *message})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return gen.DeleteOrchestratorFile204Response{}, nil
}

// filesOfMessages lists the files of each message, without content.
func filesOfMessages(ctx context.Context, q *sqlcgen.Queries, ids []uuid.UUID) (map[uuid.UUID][]sqlcgen.ListFilesOfMessagesRow, error) {
	rows, err := q.ListFilesOfMessages(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("list the files: %w", err)
	}
	out := map[uuid.UUID][]sqlcgen.ListFilesOfMessagesRow{}
	for _, r := range rows {
		if r.MessageID != nil {
			out[*r.MessageID] = append(out[*r.MessageID], r)
		}
	}
	return out, nil
}

// fileToAPI is a file as the contract shows it.
func fileToAPI(r sqlcgen.ListFilesOfMessagesRow) gen.OrchestratorFile {
	f := gen.OrchestratorFile{Id: r.ID, Name: r.Name, MediaType: r.MediaType, Size: r.Size, CreatedAt: r.CreatedAt, RemovedAt: r.RemovedAt}
	if r.RemovedReason != nil {
		reason := gen.OrchestratorFileRemoval(*r.RemovedReason)
		f.RemovedReason = &reason
	}
	return f
}
