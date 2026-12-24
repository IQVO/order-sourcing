package sourcing

import (
	"testing"

	"github.com/claudioed/order-sourcing/internal/domain/assignment"
)

// Boundary tests of Merge that the mutation run asked for (MUTATION.md).

// TestMergeAcceptsExactlyMaxLines: the union of the members' lines may hold exactly MaxLines lines;
// only one more is refused (the refusal is TestMergeCaps "a candidate that breaks the line cap").
func TestMergeAcceptsExactlyMaxLines(t *testing.T) {
	big := member("asg-2", 1)
	for i := 2; i <= assignment.MaxLines-1; i++ { // carrier 1 line + follower 199 lines = MaxLines
		big.lines = append(big.lines, assignment.Line{LineNo: i, CatalogItemID: "cat-1", Quantity: 1})
	}
	w := mergeWorld()
	w.Listings[0].AvailableQty = 1000
	m, ok := runMerge(t, w, policy(5), member("asg-1", 1), big)
	wantFollowers(t, m, ok, "asg-2")
	if got := len(m.Lines["asg-1"]) + len(m.Lines["asg-2"]); got != assignment.MaxLines {
		t.Fatalf("merged lines = %d, want %d", got, assignment.MaxLines)
	}
}

// TestMergeSearchExcludesEveryMembersNodes: the merged search excludes the union of the members'
// excluded nodes, each once: a node only the follower excluded leaves the ranked set, so the merged
// option is chosen from one candidate fewer than without the exclusion.
func TestMergeSearchExcludesEveryMembersNodes(t *testing.T) {
	carrier := member("asg-1", 1)
	carrier.excluded = []string{"fc-x"} // a node the world does not know: it removes nothing
	plain, ok := runMerge(t, mergeWorld(), policy(5), carrier, member("asg-2", 1))
	wantFollowers(t, plain, ok, "asg-2")
	refused := member("asg-2", 1)
	refused.excluded = []string{"fc-b"}
	m, ok := runMerge(t, mergeWorld(), policy(5), carrier, refused)
	wantFollowers(t, m, ok, "asg-2")
	if plain.Candidates < 2 || m.Candidates != plain.Candidates-1 {
		t.Fatalf("merged candidate count = %d, want %d (one fewer than %d without the follower's exclusion)", m.Candidates, plain.Candidates-1, plain.Candidates)
	}
	both := member("asg-3", 1)
	both.excluded = []string{"fc-b", "fc-x"}
	m, ok = runMerge(t, mergeWorld(), policy(5), carrier, refused, both)
	wantFollowers(t, m, ok, "asg-2", "asg-3")
	if m.Candidates != plain.Candidates-1 {
		t.Fatalf("merged candidate count with a repeated exclusion = %d, want %d", m.Candidates, plain.Candidates-1)
	}
}
