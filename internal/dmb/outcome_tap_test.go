package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_OutcomeTap_OutcomeTAPValidatesNestedPlansUnicodeDigitsAndDiagnosticBoundaries(t *testing.T) {
	report := outcomeParse(`# Subtest: group
    ok ١ - child
      ---
not ok 2 - text
      ...
    1..1
ok 1 - group
1..1`, 0)
	if !mcpBool(report, "valid") {
		t.Fatal("assert failed: !mcpBool(report, \"valid\")")
	}
	if boardRenderScore(report, "pass") != 2 {
		t.Fatal("assert failed: boardRenderScore(report, \"pass\") != 2")
	}
	if boardDisplay(rulesRows(report, "results")[0], "name", "") != "group / child" {
		t.Fatal("assert failed: boardDisplay(rulesRows(report, \"results\")[0], \"name\", \"\") != \"group / child\"")
	}
	for _, invalid := range []string{"ok 1 - a\nok 2 - a\n1..2", "ok 1 - a\n  ---\n1..1", "ok 2 - a\n1..1", "# Subtest: s\n    ok 1 - a\nok 1 - s\n1..1"} {
		if mcpBool(outcomeParse(invalid, 0), "valid") {
			t.Fatal("assert failed: mcpBool(outcomeParse(invalid, 0), \"valid\")")
		}
	}
}

func Test_OutcomeTap_OutcomeVerdictBindsRequiredIdentitiesAndFrozenOracleDigest(t *testing.T) {
	raw, err := jsonx.Parse(`{"required":["a","b"],"maintenance":["a"],"fixes":["b"],"baseline_required":["a"]}`)
	if err != nil {
		t.Fatal(err)
	}
	v, err := outcomeDigest(raw)
	if err != nil {
		t.Fatal(err)
	}
	if v != "8ccdbe0edb6059b3eda512ae47071ce1faad0018a618e172a53a4c897f6f18f2" {
		t.Fatal("assert failed: v != \"8ccdbe0edb6059b3eda512ae47071ce1faad0018a618e172a53a4c897f6f18f2\"")
	}
	v2, err := outcomeDigest(raw)
	if err != nil {
		t.Fatal(err)
	}
	oracle := tourPut(raw, "digest", cockpitStr(v2))
	baseline := outcomeParse("ok 1 - a\n1..1", 0)
	passing := outcomeParse("ok 1 - a\nok 2 - b\n1..2", 0)
	v3, err := outcomeVerdict(passing, baseline, oracle)
	if err != nil {
		t.Fatal(err)
	}
	if !mcpBool(v3, "approved") {
		t.Fatal("assert failed: !mcpBool(v3, \"approved\")")
	}
	skipped := outcomeParse("ok 1 - a\nok 2 - b # skip reason\n1..2", 0)
	v4, err := outcomeVerdict(skipped, baseline, oracle)
	if err != nil {
		t.Fatal(err)
	}
	if mcpBool(v4, "approved") {
		t.Fatal("assert failed: mcpBool(v4, \"approved\")")
	}
	v5, err := outcomeVerdict(baseline, baseline, oracle)
	if err != nil {
		t.Fatal(err)
	}
	if mcpBool(v5, "valid") {
		t.Fatal("assert failed: mcpBool(v5, \"valid\")")
	}
	result := rt.Try(outcomeVerdict(passing, baseline, tourPut(oracle, "x", jsonx.Value{})))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "frozen oracle digest mismatch") {
		t.Fatal("assert failed: !(ok && failure.Message == \"frozen oracle digest mismatch\")")
	}
}
