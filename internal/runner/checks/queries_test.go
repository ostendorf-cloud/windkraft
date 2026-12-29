// SPDX-License-Identifier: Elastic-2.0

package checks_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// TestMergeAsksGitHub pins the calls of a merge without a queue. The fake gh
// answers a wrong question like the right one, so only the arguments show that
// the compare goes from the base to the head.
func TestMergeAsksGitHub(t *testing.T) {
	const repo = "repos/example/shop"
	view := []string{"pr", "view", prURL, "--json", "state,headRefOid,body,mergeable,baseRefName,headRefName,title,isDraft,url"}
	s := script{View: []step{openOnMain("OPEN"), openOnMain("MERGED")}, Checks: []step{list("c", "pass")}, Merge: []step{{}}}
	res, all := mergeOnFakeClock(t, s, newChecker(), checkTimeout)
	if res.Outcome != wire.OutcomeOK {
		t.Fatalf("got %+v", res)
	}
	for _, want := range [][]string{
		view,
		{"pr", "checks", prURL, "--json", "name,bucket,link,workflow"},
		{"api", repo + "/rules/branches/main?per_page=100&page=1"},
		{"api", repo + "/branches/main"},
		{"api", repo + "/compare/main..." + headSHA, "--jq", ".behind_by"},
	} {
		if !slices.ContainsFunc(all, func(c []string) bool { return slices.Equal(c, want) }) {
			t.Errorf("no call %q in %q", want, all)
		}
	}
	// The variables of the query for the queue, and the fields its answer is read from.
	queue := findCall(all, "graphql")
	if len(queue) != 12 || !slices.Equal(queue[4:], []string{"-f", "owner=example", "-f", "name=shop", "-F", "number=42", "-f", "branch=main"}) {
		t.Fatalf("query of the queue %q", queue)
	}
	for _, field := range []string{"mergeQueue(branch:$branch)", "mergeQueueEntry{ state position }", "REMOVED_FROM_MERGE_QUEUE_EVENT", "filteredCount", "reason beforeCommit{ oid }"} {
		if !strings.Contains(queue[3], field) {
			t.Errorf("the query of the queue lacks %s", field)
		}
	}
}
