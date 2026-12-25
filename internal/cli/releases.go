// SPDX-License-Identifier: Elastic-2.0

package cli

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// NextRelease is the target of a task planned for the release after the last
// published one.
const NextRelease = "next"

// versionForm is the form of a version the API takes.
var versionForm = regexp.MustCompile(`^(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})$`)

// ParseVersion reads a version a person typed: it drops a leading v.
func ParseVersion(s string) (string, error) {
	v := strings.TrimPrefix(strings.TrimSpace(s), "v")
	if !versionForm.MatchString(v) {
		return "", fmt.Errorf("%q is not a version: use X.Y.Z, such as 0.9.0", s)
	}
	return v, nil
}

// ParseRelease reads a release a person typed: next or a version.
func ParseRelease(s string) (string, error) {
	if strings.TrimSpace(s) == NextRelease {
		return NextRelease, nil
	}
	v, err := ParseVersion(s)
	if err != nil {
		return "", fmt.Errorf("%q is not a release: use next or a version such as 0.9.0", s)
	}
	return v, nil
}

// SetTargetRelease sets the target release of the tasks, or clears it when
// release is nil. It changes every task or none.
func (c *Client) SetTargetRelease(ctx context.Context, ids []uuid.UUID, release *string) ([]gen.TaskSummary, error) {
	var out gen.TargetReleaseResult
	err := c.do(ctx, http.MethodPost, "/tasks/target-release", nil, gen.SetTargetRelease{TaskIds: ids, TargetRelease: release}, &out)
	return out.Items, err
}

// ListAllReleases returns the open and latest releases of all projects that are
// not archived: the unpublished ones by project, then the published ones,
// newest first.
func (c *Client) ListAllReleases(ctx context.Context) ([]gen.ProjectRelease, error) {
	out := []gen.ProjectRelease{}
	cursor := ""
	for {
		q := url.Values{"limit": {strconv.Itoa(pageSize)}}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		var page gen.ProjectReleaseList
		if err := c.do(ctx, http.MethodGet, "/releases", q, nil, &page); err != nil {
			return nil, err
		}
		out = append(out, page.Items...)
		if page.NextCursor == nil || *page.NextCursor == "" || len(page.Items) == 0 {
			return out, nil
		}
		cursor = *page.NextCursor
	}
}

// ListReleases returns every release of a project: next first, then the
// versions, highest first.
func (c *Client) ListReleases(ctx context.Context, project uuid.UUID) ([]gen.Release, error) {
	out := []gen.Release{}
	cursor := ""
	for {
		q := url.Values{"limit": {strconv.Itoa(pageSize)}}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		var page gen.ReleaseList
		if err := c.do(ctx, http.MethodGet, "/projects/"+project.String()+"/releases", q, nil, &page); err != nil {
			return nil, err
		}
		out = append(out, page.Items...)
		if page.NextCursor == nil || *page.NextCursor == "" || len(page.Items) == 0 {
			return out, nil
		}
		cursor = *page.NextCursor
	}
}

// GetRelease returns one release with the first tasks of each group. release
// has the form ParseRelease returns.
func (c *Client) GetRelease(ctx context.Context, project uuid.UUID, release string) (gen.ReleaseDetail, error) {
	var out gen.ReleaseDetail
	err := c.do(ctx, http.MethodGet, "/projects/"+project.String()+"/releases/"+url.PathEscape(release), nil, nil, &out)
	return out, err
}

// PublishRelease records that a version is published. A nil time is now.
func (c *Client) PublishRelease(ctx context.Context, project uuid.UUID, version string, at *time.Time) (gen.ReleaseDetail, error) {
	var out gen.ReleaseDetail
	err := c.do(ctx, http.MethodPost, "/projects/"+project.String()+"/releases/"+url.PathEscape(version)+"/publish", nil,
		gen.PublishRelease{PublishedAt: at}, &out)
	return out, err
}

// CheckRelease asks for the comparison of a published version with the Git tags.
// It does not wait for the result.
func (c *Client) CheckRelease(ctx context.Context, project uuid.UUID, version string) (gen.ReleaseDetail, error) {
	var out gen.ReleaseDetail
	err := c.do(ctx, http.MethodPost, "/projects/"+project.String()+"/releases/"+url.PathEscape(version)+"/check", nil, nil, &out)
	return out, err
}
