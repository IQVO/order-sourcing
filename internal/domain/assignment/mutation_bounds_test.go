package assignment

import "testing"

// Boundary tests the mutation run asked for (MUTATION.md).

// TestCandidateAcceptsTheLargestPolicyVersion: a policy version is accepted up to MaxInt32 (the
// Postgres integer column) and refused one above.
func TestCandidateAcceptsTheLargestPolicyVersion(t *testing.T) {
	c := cand("node-a")
	c.PolicyVersion = MaxInt32
	if _, _, err := Queue(newInput(), c, at(2), t0); err != nil {
		t.Fatalf("policyVersion %d refused: %v", MaxInt32, err)
	}
	c.PolicyVersion = MaxInt32 + 1
	if _, _, err := Queue(newInput(), c, at(2), t0); err == nil {
		t.Fatalf("policyVersion %d accepted", MaxInt32+1)
	}
}

// TestRestoreRefusesARepeatedMember: a carrier's members are distinct; a repeated id is a corrupt row.
func TestRestoreRefusesARepeatedMember(t *testing.T) {
	carrier, _, _ := mergedPair(t)
	s := carrier.Snapshot()
	s.Members = []ID{"asg-2", "asg-2"}
	if _, err := Restore(s); err == nil {
		t.Fatal("a carrier with a repeated member was restored")
	}
}
