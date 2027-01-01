// SPDX-License-Identifier: Elastic-2.0

package httpserver

import (
	"context"
	"log/slog"
	"slices"
)

// RequestLogger adds the ID before any groups opened by callers.
func RequestLogger(logger *slog.Logger) *slog.Logger {
	if _, ok := logger.Handler().(*requestHandler); ok {
		return logger
	}
	return slog.New(&requestHandler{Handler: logger.Handler()})
}

type requestHandler struct {
	slog.Handler
	// Replay groups and their attributes after binding the top-level ID.
	groups []func(slog.Handler) slog.Handler
}

func (h *requestHandler) Handle(ctx context.Context, r slog.Record) error {
	next := h.Handler
	if id := RequestID(ctx); id != "" {
		next = next.WithAttrs([]slog.Attr{slog.String("request_id", id)})
	}
	for _, apply := range h.groups {
		next = apply(next)
	}
	return next.Handle(ctx, r)
}

func (h requestHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if len(h.groups) == 0 {
		h.Handler = h.Handler.WithAttrs(attrs)
	} else {
		h.groups = append(slices.Clip(h.groups), func(next slog.Handler) slog.Handler { return next.WithAttrs(slices.Clone(attrs)) })
	}
	return &h
}

func (h requestHandler) WithGroup(name string) slog.Handler {
	h.groups = append(slices.Clip(h.groups), func(next slog.Handler) slog.Handler { return next.WithGroup(name) })
	return &h
}
