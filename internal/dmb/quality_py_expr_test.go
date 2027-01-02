package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_QualityPyExpr_PythonExpressionScoringSeparatesBooleanRunsInTernariesAndFormattedValues(t *testing.T) {
	tokens := pyFieldTokens("f'{choose(a and b and c) if x or y else fallback()}'", 0)
	m := CqMeasure{Cyclomatic: 1, Npath: 1}
	var calls rt.Set[string]
	if pyWalkExpr(tokens, 1, &m, &calls) != 3 {
		t.Fatal("assert failed: pyWalkExpr(tokens, 1, &m, &calls) != 3")
	}
	if !(m.Cognitive == 4 && m.Cyclomatic == 5 && m.Nesting == 2) {
		t.Fatal("assert failed: !(m.Cognitive == 4 && m.Cyclomatic == 5 && m.Nesting == 2)")
	}
	if !(calls.Has("choose") && calls.Has("fallback")) {
		t.Fatal("assert failed: !(calls.Has(\"choose\") && calls.Has(\"fallback\"))")
	}
}

func Test_QualityPyExpr_PythonComprehensionScoringDistinguishesNestedGeneratorsFiltersAndLambdas(t *testing.T) {
	tokens := pyFieldTokens("[use(x,y) async for x in fetch() if keep(x) for y in more(x) if ok(y)]", 0)
	m := CqMeasure{Cyclomatic: 1, Npath: 1}
	var calls rt.Set[string]
	if pyWalkExpr(tokens, 0, &m, &calls) != 0 {
		t.Fatal("assert failed: pyWalkExpr(tokens, 0, &m, &calls) != 0")
	}
	if !(m.Cognitive == 3 && m.Cyclomatic == 3 && m.Nesting == 1) {
		t.Fatal("assert failed: !(m.Cognitive == 3 && m.Cyclomatic == 3 && m.Nesting == 1)")
	}
	if !(calls.Len() == 5 && calls.Has("fetch") && calls.Has("ok")) {
		t.Fatal("assert failed: !(calls.Len() == 5 && calls.Has(\"fetch\") && calls.Has(\"ok\"))")
	}
	lambda := pyFieldTokens("lambda z: obj.run(z and y) if z else skip()", 0)
	if pyWalkExpr(lambda, 0, &m, &calls) != 0 {
		t.Fatal("assert failed: pyWalkExpr(lambda, 0, &m, &calls) != 0")
	}
	if !(m.Nesting == 2 && m.Cognitive == 5 && calls.Has("run") && calls.Has("skip")) {
		t.Fatal("assert failed: !(m.Nesting == 2 && m.Cognitive == 5 && calls.Has(\"run\") && calls.Has(\"skip\"))")
	}
}
