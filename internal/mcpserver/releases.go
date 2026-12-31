// SPDX-License-Identifier: Elastic-2.0

package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/cli"
)

type (
	releasesListIn struct {
		Project string `json:"project,omitempty" jsonschema:"name or ID of the project; empty lists all projects"`
	}
	releaseShowIn struct {
		Project string `json:"project" jsonschema:"name or ID of the project"`
		Release string `json:"release" jsonschema:"next or a version such as 0.9.0"`
	}
	releaseCheckIn struct {
		Project string `json:"project" jsonschema:"name or ID of the project"`
		Version string `json:"version" jsonschema:"the published version such as 0.9.0"`
	}
	taskTargetIn struct {
		why
		Refs    []string `json:"refs" jsonschema:"the IDs or numbers of 1 to 200 tasks"`
		Release string   `json:"release,omitempty" jsonschema:"next or a version such as 0.9.0; use this or clear"`
		Clear   bool     `json:"clear,omitempty" jsonschema:"take the tasks out of their release"`
	}
	releasePublishIn struct {
		Project     string `json:"project" jsonschema:"name or ID of the project"`
		Version     string `json:"version" jsonschema:"the published version such as 0.9.0"`
		PublishedAt string `json:"published_at,omitempty" jsonschema:"when it was published, RFC 3339; default now"`
	}
)

func (s *Server) addReleaseTools(readOnly, writes, destructive mcp.ToolAnnotations) {
	add(s, "releases_list", "List releases with the number of tasks done, late, running, waiting and not started. With a project: all its releases, next first. Without one: of all projects that are not archived, every unpublished release, the latest published version of each and older ones that need a decision, the unpublished ones by project, then the published ones, newest first.", readOnly, s.releasesList)
	add(s, "release_show", "Show the tasks of a release of a project by group, and in moved_out the tasks that were taken out of it: their target now, who moved them and, for a move of the orchestrator, why. In a published release everything outside done needs a decision. Tasks are assigned by the time they were finished, which stands for the merge time. tag_check of a published version compares this with the Git tags: in the state done, differences lists tasks whose first version tag differs and not_checked those without a result; in every other state the assignment was not checked against the tag. Fixes that were cherry-picked are not found.", readOnly, s.releaseShow)
	add(s, "release_check", "Ask to compare a published version of a project with the Git tags, through the GitHub App of the server. It changes nothing of a task or a release and does not wait: release_show has the result in tag_check.", writes, s.releaseCheck)
	add(s, "task_set_target_release", "Set the release 1 to 200 tasks are planned for, or clear it. It works in every state. All named tasks change or none.", writes, s.taskSetTargetRelease)
	add(s, "release_publish", "Say that a version of a project is published. It cannot be undone, so ask the person first. A new highest version takes over every next, and finished tasks get the version as their real one.", destructive, s.releasePublish)
}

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
	if len(in.Refs) == 0 || len(in.Refs) > cli.MaxTargetTasks {
		return nil, fmt.Errorf("refs needs 1 to %d tasks", cli.MaxTargetTasks)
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
