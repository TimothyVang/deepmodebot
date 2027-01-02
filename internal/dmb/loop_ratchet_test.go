package dmb

import (
	"testing"
)

func Test_LoopRatchet_LoopRatchetTightensMetricsAndOnlyCreditsTestsWithinTheMassAllowance(t *testing.T) {
	baseline := RatchetMetrics{
		SchemaVersion:   1,
		CodeLines:       55,
		TestLines:       7,
		Functions:       2,
		HighCcMassPct:   2.5,
		MassCc:          12.0,
		TrivialWrappers: 1,
		SkillMdBytes:    60,
	}
	next := RatchetMetrics{
		SchemaVersion:   1,
		CodeLines:       58,
		TestLines:       14,
		Functions:       3,
		HighCcMassPct:   2.0,
		MassCc:          28.0,
		TrivialWrappers: 0,
		SkillMdBytes:    58,
	}
	floor := loopTighter(baseline, next)
	if !(floor.TestLines == 7 && floor.CodeLines == 55 && floor.Functions == 3) {
		t.Fatal("assert failed: !(floor.TestLines == 7 && floor.CodeLines == 55 && floor.Functions == 3)")
	}
	if !(floor.HighCcMassPct == 2.0 && floor.TrivialWrappers == 0 && floor.MassCc == 12.0) {
		t.Fatal("assert failed: !(floor.HighCcMassPct == 2.0 && floor.TrivialWrappers == 0 && floor.MassCc == 12.0)")
	}
	next.MassCc = 27.0
	if loopTighter(baseline, next).TestLines != 14 {
		t.Fatal("assert failed: loopTighter(baseline, next).TestLines != 14")
	}
}
