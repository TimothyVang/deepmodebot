package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_Mutate_MutationScannerSkipsStringsCommentsTestCodeAndDuplicateReturnConstants(t *testing.T) {
	text := `pub fn check(a: i32, b: i32, flag: bool) -> bool {
    // a == b
    let msg = r#"a == b and true"#;
    if a < b && !flag {
        return true;
    }
    a + b == 10
}
#[cfg(test)]
mod tests { fn t() { let _ = 1 == 1; } }
`
	items := mutationFile("src/lib.rs", "rust", text, rt.Set[int]{}, true)
	var ops rt.Set[string]
	returns := 0
	for _, item := range items {
		if !(item.Line != 2 && item.Line != 3 && item.Line < 9) {
			t.Fatal("assert failed: !(item.Line != 2 && item.Line != 3 && item.Line < 9)")
		}
		if item.Line == 5 {
			returns++
		}
		ops.Insert(item.Site.Operator)
	}
	if returns != 1 {
		t.Fatal("assert failed: returns != 1")
	}
	for _, op := range []string{"rel-swap", "logic-swap", "drop-not", "guard-true", "guard-false", "bool-swap", "arith-swap", "eq-swap"} {
		if !ops.Has(op) {
			t.Fatal("assert failed: !ops.Has(op)")
		}
	}
	js := "const r = /true|x == x/;\nconst s = 'false';\nif (a === b) {\n"
	changed := mutationHunks("@@ -1,0 +1,3 @@\n@@ -8 +9,0 @@\n@@ -10 +10 @@")
	if !(changed.Len() == 4 && changed.Has(10) && !changed.Has(9)) {
		t.Fatal("assert failed: !(changed.Len() == 4 && changed.Has(10) && !changed.Has(9))")
	}
	hits := mutationFile("ui.ts", "js", js, changed, false)
	if !(len(hits) == 3 && hits[0].Line == 3 && hits[0].Mutated == "if (a !== b) {") {
		t.Fatal("assert failed: !(len(hits) == 3 && hits[0].Line == 3 && hits[0].Mutated == \"if (a !== b) {\")")
	}
	py := `'''not True
or False'''
return 'héllo'
if __name__ == '__main__':
    return 1
`
	sites := mutationFile("app.py", "python", py, rt.Set[int]{}, true)
	if !(len(sites) == 1 && sites[0].Mutated == "return ''") {
		t.Fatal("assert failed: !(len(sites) == 1 && sites[0].Mutated == \"return ''\")")
	}
}

func Test_Mutate_MutationSamplingUsesSeededSplitMix64AndPrioritizesDistinctLines(t *testing.T) {
	state := -7046029254386353131
	if mutationRandom(&state) != 0x6e789e6aa1b965f4 {
		t.Fatal("assert failed: mutationRandom(&state) != 0x6e789e6aa1b965f4")
	}
	items := mutationFile("x.py", "python", "if a<b and not flag:\n    return 1\n", rt.Set[int]{}, true)
	spread := mutationSpread(&items, 0)
	if !(len(spread) == 6 && spread[0].Line != spread[1].Line) {
		t.Fatal("assert failed: !(len(spread) == 6 && spread[0].Line != spread[1].Line)")
	}
	if mutationLanguage("src/main.ts") != "js" {
		t.Fatal("assert failed: mutationLanguage(\"src/main.ts\") != \"js\"")
	}
	for _, name := range []string{"README.md", "spec/demo.rs", "test/sample.ts", "app.spec.ts", "lib.d.ts", ".scratch/main.rs", "abc_test.go"} {
		if mutationLanguage(name) != "" {
			t.Fatal("assert failed: mutationLanguage(name) != \"\"")
		}
	}
}

func Test_Mutate_MutationGateRecognizesParseFailuresEmptySuitesAndInvalidThresholds(t *testing.T) {
	for _, value := range []string{"NaN", "inf", "-inf", "-0.1", "0", "0.0", "100.1", "abc"} {
		if rt.Try(mutationOptions([]string{"run", "--base", "HEAD", "--min-score", value})).Err == nil {
			t.Fatal("assert failed: rt.Try(mutationOptions([]string{\"run\", \"--base\", \"HEAD\", \"--min-score\", value})).Err == nil")
		}
	}
	if rt.Try(mutationOptions([]string{"--base", "HEAD", "--min-score"})).Err == nil {
		t.Fatal("assert failed: rt.Try(mutationOptions([]string{\"--base\", \"HEAD\", \"--min-score\"})).Err == nil")
	}
	v, err := mutationOptions([]string{"--base", "HEAD", "--min-score", "85"})
	if err != nil {
		t.Fatal(err)
	}
	if v.MinScore != 0.85 {
		t.Fatal("assert failed: v.MinScore != 0.85")
	}
	v2, err := mutationOptions([]string{"--base", "HEAD", "--min-score", "1"})
	if err != nil {
		t.Fatal(err)
	}
	if v2.MinScore != 1.0 {
		t.Fatal("assert failed: v2.MinScore != 1.0")
	}
	if !mutationCompileFailure("js", "src/app.ts(12,5): error TS2322: Type mismatch.") {
		t.Fatal("assert failed: !mutationCompileFailure(\"js\", \"src/app.ts(12,5): error TS2322: Type mismatch.\")")
	}
	if !mutationCompileFailure("js", "src/app.ts:4:9 - error TS1005: ';' expected.") {
		t.Fatal("assert failed: !mutationCompileFailure(\"js\", \"src/app.ts:4:9 - error TS1005: ';' expected.\")")
	}
	for _, line := range []string{"  SyntaxError: invalid syntax", "    IndentationError: bad indent", "\tTabError: tab", "E     SyntaxError: invalid syntax"} {
		if !mutationCompileFailure("python", line) {
			t.Fatal("assert failed: !mutationCompileFailure(\"python\", line)")
		}
	}
	if mutationCompileFailure("python", "AssertionError: 1 != 2") {
		t.Fatal("assert failed: mutationCompileFailure(\"python\", \"AssertionError: 1 != 2\")")
	}
	if mutationCompileFailure("js", "AssertionError: expected 1 to equal 2") {
		t.Fatal("assert failed: mutationCompileFailure(\"js\", \"AssertionError: expected 1 to equal 2\")")
	}
	if !mutationCompileFailure("go", "FAIL\tmod/example [build failed]") {
		t.Fatal("assert failed: !mutationCompileFailure(\"go\", \"FAIL\\tmod/example [build failed]\")")
	}
	if !mutationCompileFailure("rust", "error: could not compile foo") {
		t.Fatal("assert failed: !mutationCompileFailure(\"rust\", \"error: could not compile foo\")")
	}
	if !mutationNoTests("cargo", "running 0 tests") {
		t.Fatal("assert failed: !mutationNoTests(\"cargo\", \"running 0 tests\")")
	}
	if mutationNoTests("cargo", "running 2 tests\nrunning 0 tests") {
		t.Fatal("assert failed: mutationNoTests(\"cargo\", \"running 2 tests\\nrunning 0 tests\")")
	}
	if !mutationNoTests("node", "# tests 0") {
		t.Fatal("assert failed: !mutationNoTests(\"node\", \"# tests 0\")")
	}
}

func Test_Mutate_MutationReportsExcludeInvalidCandidatesAndDistinguishTimeoutsFromSurvivingBoundaries(t *testing.T) {
	items := mutationFile("x.py", "python", "return a < b\nreturn 0\n", rt.Set[int]{}, true)
	if len(items) != 2 {
		t.Fatal("assert failed: len(items) != 2")
	}
	report := MutationReport{}
	mutationRecord(&report, items[0], new(int32(0)), "")
	mutationRecord(&report, items[1], new(int32(1)), "AssertionError")
	mutationRecord(&report, items[1], new(int32(1)), "SyntaxError: invalid syntax")
	strict := rt.Clone(report)
	mutationScore(&report, 0.5)
	if !(rt.Equal(report.Score, new(float64(0.5))) && len(report.Violations) == 0 && len(report.Notes) == 1) {
		t.Fatal("assert failed: !(rt.Equal(report.Score, new(float64(0.5))) && len(report.Violations) == 0 && len(report.Notes) == 1)")
	}
	if !(report.Invalid == 1 && report.Killed == 1 && len(report.Boundary) == 1 && len(report.Survived) == 0) {
		t.Fatal("assert failed: !(report.Invalid == 1 && report.Killed == 1 && len(report.Boundary) == 1 && len(report.Survived) == 0)")
	}
	mutationRecord(&strict, items[1], nil, "timed out")
	mutationScore(&strict, 0.6)
	if !(len(strict.Violations) == 2 && strings.HasPrefix(strict.Violations[0], "timeout: x.py:2 : ")) {
		t.Fatal("assert failed: !(len(strict.Violations) == 2 && strings.HasPrefix(strict.Violations[0], \"timeout: x.py:2 : \"))")
	}
	if !strings.HasPrefix(strict.Violations[1], "survived-boundary: x.py:1: ") {
		t.Fatal("assert failed: !strings.HasPrefix(strict.Violations[1], \"survived-boundary: x.py:1: \")")
	}
	data, err := jsonx.Parse(mutationJSON(strict))
	if err != nil {
		t.Fatal(err)
	}
	rows := rulesRows(data, "mutants")
	if !(len(rows) == 4 && boardDisplay(rows[3], "detail", "") == "timed out") {
		t.Fatal("assert failed: !(len(rows) == 4 && boardDisplay(rows[3], \"detail\", \"\") == \"timed out\")")
	}
	if len(rulesRows(data, "survived_boundary")) != 1 {
		t.Fatal("assert failed: len(rulesRows(data, \"survived_boundary\")) != 1")
	}
}

func Test_Mutate_MutationWritesStayInTheDisposableCopyAndPreserveTheWorktree(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	root, err := h.Fs.Resolve(".")
	if err != nil {
		t.Fatal(err)
	}
	dir := nativeJoin(root, "fixture")
	copyValue := nativeJoin(root, "copy")
	if err := mutationMkdir(h, nativeJoin(dir, "src")); err != nil {
		t.Fatal(err)
	}
	source := nativeJoin(dir, "src/app.js")
	raw := "return x === 2;\r\n"
	if err := h.Fs.WriteText(source, raw); err != nil {
		t.Fatal(err)
	}
	if err := mutationCopy(h, dir, []string{"src/app.js"}, copyValue); err != nil {
		t.Fatal(err)
	}
	dest, err := f2pPathAt(h, copyValue, "src/app.js")
	if err != nil {
		t.Fatal(err)
	}
	v, err := h.Fs.ReadText(dest)
	if err != nil {
		t.Fatal(err)
	}
	if v != raw {
		t.Fatal("assert failed: v != raw")
	}
	items := mutationFile("src/app.js", "js", raw, rt.Set[int]{}, true)
	if len(items) != 1 {
		t.Fatal("assert failed: len(items) != 1")
	}
	if err := h.Fs.WriteText(dest, mutationReplace(raw, items[0].Site)); err != nil {
		t.Fatal(err)
	}
	v2, err := h.Fs.ReadText(dest)
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "return x !== 2;\r\n" {
		t.Fatal("assert failed: v2 != \"return x !== 2;\\r\\n\"")
	}
	v3, err := h.Fs.ReadText(source)
	if err != nil {
		t.Fatal(err)
	}
	if v3 != raw {
		t.Fatal("assert failed: v3 != raw")
	}
	f2pCleanup(h, copyValue)
	if !(!fileExists(h, dest) && fileExists(h, source)) {
		t.Fatal("assert failed: !(!fileExists(h, dest) && fileExists(h, source))")
	}
}
