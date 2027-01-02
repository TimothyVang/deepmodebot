package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_LoopRatchetVerdict_LoopRatchetCapsComplexityGrowthAndCreditsTestedChangesAgainstTheFloor(t *testing.T) {
	base := RatchetMetrics{
		SchemaVersion:   1,
		CodeLines:       100,
		TestLines:       10,
		Functions:       5,
		HighCcMassPct:   12.0,
		MassCc:          100.0,
		TrivialWrappers: 1,
		SkillMdBytes:    500,
	}
	next := base
	next.CodeLines += 10
	next.MassCc += 20.0
	blocked := loopEvaluateRatchet(base, next, new(base), false)
	if !(!blocked.Passed && rt.Equal(blocked.Reason, new("total cyclomatic mass (120.00) exceeds ratchet floor allowance (115.00)"))) {
		t.Fatal("assert failed: !(!blocked.Passed && rt.Equal(blocked.Reason, new(\"total cyclomatic mass (120.00) exceeds ratchet floor allowance (115.00)\")))")
	}
	if loopEvaluateRatchet(base, next, nil, true).Passed {
		t.Fatal("assert failed: loopEvaluateRatchet(base, next, nil, true).Passed")
	}
	next.TestLines += 5
	approved := loopEvaluateRatchet(base, next, new(base), true)
	if !(approved.Passed && approved.Improved) {
		t.Fatal("assert failed: !(approved.Passed && approved.Improved)")
	}
	if approved.Summary != "code_sloc 100 -> 110 (+10), test_sloc 10 -> 15 (+5), mass_cc 100.00 -> 120.00 (+20.00), high_cc_pct 12.00 -> 12.00 (+0.00), wrappers 1 -> 1, skill_bytes 500 -> 500" {
		t.Fatal("assert failed: approved.Summary != \"code_sloc 100 -> 110 (+10), test_sloc 10 -> 15 (+5), mass_cc 100.00 -> 120.00 (+20.00), high_cc_pct 12.00 -> 12.00 (+0.00), wrappers 1 -> 1, skill_bytes 500 -> 500\"")
	}
	next.HighCcMassPct += 0.26
	if loopEvaluateRatchet(base, next, nil, false).Passed {
		t.Fatal("assert failed: loopEvaluateRatchet(base, next, nil, false).Passed")
	}
	next.TrivialWrappers++
	if !rt.Equal(loopEvaluateRatchet(base, next, nil, false).Reason, new("trivial wrapper count increased")) {
		t.Fatal("assert failed: !rt.Equal(loopEvaluateRatchet(base, next, nil, false).Reason, new(\"trivial wrapper count increased\"))")
	}
}
