// SPDX-License-Identifier: Elastic-2.0

package tagcheck

import (
	"cmp"
	"regexp"
	"slices"
	"strconv"

	"github.com/ostendorf-cloud/windkraft/internal/githubapp"
)

// versionTag is the tag of one version.
type versionTag struct {
	version string // X.Y.Z
	parts   [3]int
	sha     string
}

// tagName is a version tag: the version form of the releases, with or without a
// leading v. A pre-release or a prefix makes it another tag.
var tagName = regexp.MustCompile(`^(v?)((0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8}))$`)

// versionTags keeps the version tags, the lowest version first. When both forms
// exist for a version, vX.Y.Z counts.
func versionTags(tags []githubapp.Tag) []versionTag {
	byVersion := map[string]versionTag{}
	withV := map[string]bool{}
	for _, t := range tags {
		m := tagName.FindStringSubmatch(t.Name)
		if m == nil || (withV[m[2]] && m[1] == "") {
			continue
		}
		v := versionTag{version: m[2], sha: t.SHA}
		for i := range v.parts {
			v.parts[i], _ = strconv.Atoi(m[3+i])
		}
		byVersion[v.version] = v
		withV[v.version] = m[1] == "v"
	}
	out := make([]versionTag, 0, len(byVersion))
	for _, v := range byVersion {
		out = append(out, v)
	}
	slices.SortFunc(out, func(a, b versionTag) int {
		return cmp.Or(cmp.Compare(a.parts[0], b.parts[0]), cmp.Compare(a.parts[1], b.parts[1]), cmp.Compare(a.parts[2], b.parts[2]))
	})
	return out
}
