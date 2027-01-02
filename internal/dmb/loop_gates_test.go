package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_LoopGates_LoopBaselineAbsorbsOnlyMatchingFileAndRuleOccurrences(t *testing.T) {
	var prior rt.Map[string, int]
	prior.Insert(loopSlopKey("source", "A"), 1)
	findings := []rt.Tuple4[string, int, string, string]{rt.Tuple4[string, int, string, string]{A: "source", B: 1, C: "A", D: "old"}, rt.Tuple4[string, int, string, string]{A: "source", B: 2, C: "A", D: "new"}, rt.Tuple4[string, int, string, string]{A: "source", B: 3, C: "B", D: "another"}}
	found := loopNewRuleViolations(findings, prior, "slop_guard", "forbid_slop")
	if found == nil {
		t.Fatal(DbError{Message: "missing violation"})
	}
	g := *found
	if g.Output != "[forbid_slop gate failed]\nsource:2: [A] new\nsource:3: [B] another\n" {
		t.Fatal("assert failed: g.Output != \"[forbid_slop gate failed]\\nsource:2: [A] new\\nsource:3: [B] another\\n\"")
	}
}
