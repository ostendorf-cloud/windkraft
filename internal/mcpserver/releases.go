// SPDX-License-Identifier: Elastic-2.0

package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/cli"
)

// maxTargetTasks is the most tasks one change of the target release takes.
const maxTargetTasks = 200

func (s *Server) releasesList(ctx context.Context, in releasesListIn) (any, error) {
	if in.Project == "" {
		return s.c.ListAllReleases(ctx)
	}
	p, err := s.c.FindProject(ctx, in.Project)
	if err != nil {
		return nil, err
	}
	return s.c.ListReleases(ctx, p.Id)
}

func (s *Server) releaseShow(ctx context.Context, in releaseShowIn) (any, error) {
	release, err := cli.ParseRelease(in.Release)
	if err != nil {
		return nil, err
	}
	p, err := s.c.FindProject(ctx, in.Project)
	if err != nil {
		return nil, err
	}
	return s.c.GetRelease(ctx, p.Id, release)
}

func (s *Server) releaseCheck(ctx context.Context, in releaseCheckIn) (any, error) {
	version, err := cli.ParseVersion(in.Version)
	if err != nil {
		return nil, err
	}
	p, err := s.c.FindProject(ctx, in.Project)
	if err != nil {
		return nil, err
	}
	return s.c.CheckRelease(ctx, p.Id, version)
}

func (s *Server) taskSetTargetRelease(ctx context.Context, in taskTargetIn) (any, error) {
	if len(in.Refs) == 0 || len(in.Refs) > maxTargetTasks {
		return nil, fmt.Errorf("refs needs 1 to %d tasks", maxTargetTasks)
	}
	if (strings.TrimSpace(in.Release) != "") == in.Clear {
		return nil, errors.New("use release or clear, exactly one of them")
	}
	var target *string
	if !in.Clear {
		release, err := cli.ParseRelease(in.Release)
		if err != nil {
			return nil, err
		}
		target = &release
	}
	ids := make([]uuid.UUID, 0, len(in.Refs))
	for _, ref := range in.Refs {
		t, err := s.c.FindTask(ctx, ref)
		if err != nil {
			return nil, fmt.Errorf("task %s: %w", ref, err)
		}
		ids = append(ids, t.Id)
	}
	return s.c.SetTargetRelease(ctx, ids, target)
}

func (s *Server) releasePublish(ctx context.Context, in releasePublishIn) (any, error) {
	version, err := cli.ParseVersion(in.Version)
	if err != nil {
		return nil, err
	}
	var at *time.Time
	if in.PublishedAt != "" {
		t, err := time.Parse(time.RFC3339, in.PublishedAt)
		if err != nil {
			return nil, fmt.Errorf("published_at is %q: use RFC 3339", in.PublishedAt)
		}
		at = &t
	}
	p, err := s.c.FindProject(ctx, in.Project)
	if err != nil {
		return nil, err
	}
	return s.c.PublishRelease(ctx, p.Id, version, at)
}
