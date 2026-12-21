// SPDX-License-Identifier: Elastic-2.0

package mcpserver

import (
	"context"
	"fmt"
	"strings"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// maxIncoming is the most items one call returns.
const maxIncoming = 200

func (s *Server) sourcesList(ctx context.Context, _ noInput) (any, error) {
	return s.c.ListSources(ctx)
}

func (s *Server) incomingList(ctx context.Context, in incomingListIn) (any, error) {
	state := gen.IncomingState(strings.ToLower(strings.TrimSpace(in.State)))
	switch state {
	case "":
		state = gen.IncomingStateWaiting
	case "all":
		state = ""
	case gen.IncomingStateWaiting, gen.IncomingStateStarted, gen.IncomingStateIgnored:
	default:
		return nil, fmt.Errorf("state is %q: use waiting, started, ignored or all", in.State)
	}
	limit := in.Limit
	if limit <= 0 {
		limit = 50
	}
	return s.c.ListIncomingItems(ctx, state, min(limit, maxIncoming))
}
