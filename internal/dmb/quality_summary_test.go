package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_QualitySummary_QualityKeepsTestsSeparateAndRanksTiesByQualifiedName(t *testing.T) {
	if !(cqTestPath("lib/FIXTURE/source.rs") && cqTestPath("a.spec.ts")) {
		t.Fatal("assert failed: !(cqTestPath(\"lib/FIXTURE/source.rs\") && cqTestPath(\"a.spec.ts\"))")
	}
	if !(!cqTestPath("test.ts") && !cqTestPath("lib/contest/code.js")) {
		t.Fatal("assert failed: !(!cqTestPath(\"test.ts\") && !cqTestPath(\"lib/contest/code.js\"))")
	}
	a := cqFunction("lib.rs", "a", 1, 1, 0, 1, CqMeasure{Cognitive: 5, Cyclomatic: 1, Npath: 1})
	b := cqFunction("lib.rs", "b", 2, 2, 0, 1, CqMeasure{Cognitive: 5, Cyclomatic: 1, Npath: 1})
	report := cqSummary(".", []CqFileSummary{}, []CqFunction{a, b})
	if report.Erosion.Top20CognitiveSharePct != 50.0 {
		t.Fatal("assert failed: report.Erosion.Top20CognitiveSharePct != 50.0")
	}
	row, ok := report.Complexity.Get("cognitive")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if row.Worst == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if row.Worst.Name != "b" {
		t.Fatal("assert failed: row.Worst.Name != \"b\"")
	}
}
