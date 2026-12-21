// SPDX-License-Identifier: Elastic-2.0

// Package condition holds the kinds of start conditions of a task and the rules
// for their targets. The server checks a condition when a plan names it, and a
// runner reads the same target when it probes the condition.
package condition

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// The kinds of condition.
const (
	TaskDone          = "task_done"
	PullRequestMerged = "pull_request_merged"
	ReleasePublished  = "release_published"
	ImagePublished    = "image_published"
	HTTPVersion       = "http_version"
)

// Kinds lists every kind.
var Kinds = []string{TaskDone, PullRequestMerged, ReleasePublished, ImagePublished, HTTPVersion}

// MaxJSONFieldDepth bounds the dotted path of a JSON field.
const MaxJSONFieldDepth = 10

var (
	ownerName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,38}$`)
	repoName  = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)
	digits    = regexp.MustCompile(`^[1-9][0-9]{0,8}$`)
	digest    = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	tagName   = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,127}$`)
	repoPath  = regexp.MustCompile(`^[a-z0-9]+(?:[._-][a-z0-9]+)*(?:/[a-z0-9]+(?:[._-][a-z0-9]+)*)*$`)
	registry  = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]*[A-Za-z0-9])?(:[0-9]{1,5})?$`)
	fieldPart = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
)

// PullRequest names a pull request on github.com.
type PullRequest struct {
	Owner, Repo string
	Number      int
}

// ParsePullRequest reads https://github.com/<owner>/<repository>/pull/<number>
// strictly: no user, port, query, fragment, escape or trailing text.
func ParsePullRequest(raw string) (PullRequest, error) {
	bad := errors.New("must be https://github.com/<owner>/<repository>/pull/<number>")
	if len(raw) > 300 || strings.ContainsAny(raw, "%\\ \t\r\n\x00") {
		return PullRequest{}, bad
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host != "github.com" || u.User != nil || u.RawQuery != "" ||
		u.Fragment != "" || u.Opaque != "" || u.ForceQuery {
		return PullRequest{}, bad
	}
	parts := strings.Split(strings.TrimPrefix(u.Path, "/"), "/")
	if len(parts) != 4 || parts[2] != "pull" || !ownerName.MatchString(parts[0]) || !repoName.MatchString(parts[1]) ||
		!digits.MatchString(parts[3]) || strings.HasPrefix(u.Path, "//") {
		return PullRequest{}, bad
	}
	n, err := strconv.Atoi(parts[3])
	if err != nil {
		return PullRequest{}, bad
	}
	return PullRequest{Owner: parts[0], Repo: parts[1], Number: n}, nil
}

// ParseRepository reads https://github.com/<owner>/<repository> strictly. A
// trailing ".git" is dropped.
func ParseRepository(raw string) (owner, repo string, err error) {
	bad := errors.New("must be https://github.com/<owner>/<repository>")
	if len(raw) > 300 || strings.ContainsAny(raw, "%\\ \t\r\n\x00") {
		return "", "", bad
	}
	u, perr := url.Parse(raw)
	if perr != nil || u.Scheme != "https" || u.Host != "github.com" || u.User != nil || u.RawQuery != "" ||
		u.Fragment != "" || u.Opaque != "" || u.ForceQuery {
		return "", "", bad
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) != 2 {
		return "", "", bad
	}
	name := strings.TrimSuffix(parts[1], ".git")
	if !ownerName.MatchString(parts[0]) || !repoName.MatchString(name) || name == "." || name == ".." {
		return "", "", bad
	}
	return parts[0], name, nil
}

// Image names an image in an OCI registry.
type Image struct {
	Registry   string
	Repository string
	Tag        string
}

// ParseImage reads registry/repository:tag. The registry is always named, so no
// default registry is guessed. A digest in the reference is refused: the digest
// is the expected value of the condition.
func ParseImage(ref string) (Image, error) {
	bad := errors.New("must be <registry>/<repository>:<tag>")
	if len(ref) > 400 || strings.ContainsAny(ref, "@ \t\r\n\x00") {
		return Image{}, bad
	}
	slash := strings.Index(ref, "/")
	if slash <= 0 {
		return Image{}, bad
	}
	reg, rest := ref[:slash], ref[slash+1:]
	colon := strings.LastIndex(rest, ":")
	if colon <= 0 {
		return Image{}, bad
	}
	repo, tag := rest[:colon], rest[colon+1:]
	if !registry.MatchString(reg) || !repoPath.MatchString(repo) || !tagName.MatchString(tag) {
		return Image{}, bad
	}
	return Image{Registry: reg, Repository: repo, Tag: tag}, nil
}

// ValidDigest reports whether s is a sha256 digest.
func ValidDigest(s string) bool { return digest.MatchString(s) }

// CheckHTTPTarget checks the URL of an http_version condition.
func CheckHTTPTarget(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.Fragment != "" || len(raw) > 2000 {
		return errors.New("must be an http or https URL without user info and fragment")
	}
	return nil
}

// CheckJSONField checks a dotted path such as build.version.
func CheckJSONField(path string) error {
	parts := strings.Split(path, ".")
	if len(parts) > MaxJSONFieldDepth {
		return fmt.Errorf("must have at most %d parts", MaxJSONFieldDepth)
	}
	for _, p := range parts {
		if !fieldPart.MatchString(p) {
			return errors.New("must be a dotted path of names")
		}
	}
	return nil
}

// Problem is a field of a condition that does not fit its kind.
type Problem struct {
	Field  string
	Detail string
}

// Check applies the rules of a kind to the fields of a condition that is not
// task_done. It returns the first problem, or nil.
func Check(kind, target, expect, jsonField string) *Problem {
	switch kind {
	case PullRequestMerged:
		if _, err := ParsePullRequest(target); err != nil {
			return &Problem{"target", err.Error()}
		}
		return only(expect, jsonField, "expect", "json_field")
	case ReleasePublished:
		if _, _, err := ParseRepository(target); err != nil {
			return &Problem{"target", err.Error()}
		}
		if strings.TrimSpace(expect) == "" || len(expect) > 200 || strings.ContainsAny(expect, " \t\r\n\x00/\\") {
			return &Problem{"expect", "must name the tag or release, without spaces or slashes"}
		}
		if jsonField != "" {
			return &Problem{"json_field", "is not used by this kind"}
		}
	case ImagePublished:
		if _, err := ParseImage(target); err != nil {
			return &Problem{"target", err.Error()}
		}
		if expect != "" && !ValidDigest(expect) {
			return &Problem{"expect", "must be a digest like sha256:<64 hex digits>"}
		}
		if jsonField != "" {
			return &Problem{"json_field", "is not used by this kind"}
		}
	case HTTPVersion:
		if err := CheckHTTPTarget(target); err != nil {
			return &Problem{"target", err.Error()}
		}
		if strings.TrimSpace(expect) == "" {
			return &Problem{"expect", "is required: a URL that merely answers proves nothing"}
		}
		if jsonField != "" {
			if err := CheckJSONField(jsonField); err != nil {
				return &Problem{"json_field", err.Error()}
			}
		}
	default:
		return &Problem{"kind", "is not a kind of condition"}
	}
	return nil
}

func only(a, b, an, bn string) *Problem {
	if a != "" {
		return &Problem{an, "is not used by this kind"}
	}
	if b != "" {
		return &Problem{bn, "is not used by this kind"}
	}
	return nil
}
