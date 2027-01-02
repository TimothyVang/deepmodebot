package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_ImpactPlan_ImpactControlsParseSeedAndRepeatedExclusionListsAndRejectInvalidLimits(t *testing.T) {
	opt, err := impactPlanOptions([]string{"plan", "--controls", "--seed=-11", "--id", "run", "--exclude=a", "--exclude", "b"})
	if err != nil {
		t.Fatal(err)
	}
	if !(rt.Equal(opt.Seed.AsInt64(), new(int64(-11))) && len(opt.Excluded) == 2) {
		t.Fatal("assert failed: !(rt.Equal(opt.Seed.AsInt64(), new(int64(-11))) && len(opt.Excluded) == 2)")
	}
	if rt.Try(impactPlanOptions([]string{"run", "--id", "run", "--limit", "0"})).Err == nil {
		t.Fatal("assert failed: rt.Try(impactPlanOptions([]string{\"run\", \"--id\", \"run\", \"--limit\", \"0\"})).Err == nil")
	}
	if rt.Try(impactPlanOptions([]string{"plan", "--controls", "--seed", "1.5", "--id", "run"})).Err == nil {
		t.Fatal("assert failed: rt.Try(impactPlanOptions([]string{\"plan\", \"--controls\", \"--seed\", \"1.5\", \"--id\", \"run\"})).Err == nil")
	}
	if rt.Try(impactPlanOptions([]string{"preflight", "--id", "run", "--limit=1"})).Err == nil {
		t.Fatal("assert failed: rt.Try(impactPlanOptions([]string{\"preflight\", \"--id\", \"run\", \"--limit=1\"})).Err == nil")
	}
}
