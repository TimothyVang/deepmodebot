package main

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_LoopPlan_PlanFixturesDistinguishMinorityReportsFromDuplicateReviewLenses(t *testing.T) {
	plan, err := parse(planCandidate())
	if err != nil {
		t.Fatal(err)
	}
	v, err := field(plan, "manifest")
	if err != nil {
		t.Fatal(err)
	}
	if err := require(rt.Equal(v.AsString(), new(planManifestValue)), "manifest path mismatch"); err != nil {
		t.Fatal(err)
	}
	v2, err := parse(planVotes("approved"))
	if err != nil {
		t.Fatal(err)
	}
	votes, err := arrayOf(v2)
	if err != nil {
		t.Fatal(err)
	}
	if !(len(votes) == 3 && !rt.Equal(votes[0], votes[1])) {
		t.Fatal("assert failed: !(len(votes) == 3 && !rt.Equal(votes[0], votes[1]))")
	}
	v3, err := parse(planVotes("duplicate"))
	if err != nil {
		t.Fatal(err)
	}
	duplicate, err := arrayOf(v3)
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(duplicate[0], duplicate[1]) {
		t.Fatal("assert failed: !rt.Equal(duplicate[0], duplicate[1])")
	}
}
