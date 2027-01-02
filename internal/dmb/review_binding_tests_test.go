package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_ReviewBindingTests_IncrementalBindingsPreserveIntegerLimitsWhileIgnoringNumbersInQuotedText(t *testing.T) {
	for _, bad := range []string{"{\"value\":18446744073709551616}", "{\"value\":-9223372036854775809}"} {
		if rt.Try(rvParseIncremental([]byte(bad))).Err == nil {
			t.Fatal("assert failed: rt.Try(rvParseIncremental([]byte(bad))).Err == nil")
		}
	}
	if _, err := rvParseIncremental([]byte(`{"value":18446744073709551615,"text":"18446744073709551616","min":-9223372036854775808}`)); err != nil {
		t.Fatal(err)
	}
}

func Test_ReviewBindingTests_ReviewTreeBindsFileModesAndDependenciesInSortedPathOrder(t *testing.T) {
	old, err := rvTreeRows("100644 blob aa\tb.js\x00100644 blob bb\ta.js\x00")
	if err != nil {
		t.Fatal(err)
	}
	newValue, err := rvTreeRows("100755 blob aa\tb.js\x00100644 blob cc\tc.js\x00")
	if err != nil {
		t.Fatal(err)
	}
	v, err := rvParse([]byte(`{"b.js":["a.js","c.js"]}`))
	if err != nil {
		t.Fatal(err)
	}
	files, changed, err := rvBindingFiles(v, old, newValue)
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(changed, []string{"a.js", "b.js", "c.js"}) {
		t.Fatal("assert failed: !rt.Equal(changed, []string{\"a.js\", \"b.js\", \"c.js\"})")
	}
	v2, ok := files.Get("b.js")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	deps, ok2 := v2.Get("dependencies")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	v3, ok3 := deps.Get("a.js")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if !v3.IsNull() {
		t.Fatal("assert failed: !v3.IsNull()")
	}
	v4, ok4 := deps.Get("c.js")
	if !ok4 {
		t.Fatal(rt.NotFound{})
	}
	if boardDisplay(v4, "blob", "") != "cc" {
		t.Fatal("assert failed: boardDisplay(v4, \"blob\", \"\") != \"cc\"")
	}
	if rt.Try(rvBindingContext([]jsonx.Value{cockpitStr("b.js"), cockpitStr("b.js")}, old, newValue)).Err == nil {
		t.Fatal("assert failed: rt.Try(rvBindingContext([]jsonx.Value{cockpitStr(\"b.js\"), cockpitStr(\"b.js\")}, old, newValue)).Err == nil")
	}
	if rt.Try(rvTreeRows("100644 blob aa\tB.js\x00100644 blob bb\tb.js\x00")).Err == nil {
		t.Fatal("assert failed: rt.Try(rvTreeRows(\"100644 blob aa\\tB.js\\x00100644 blob bb\\tb.js\\x00\")).Err == nil")
	}
	if rt.Try(rvTreeRows("120000 blob aa\tlink\x00")).Err == nil {
		t.Fatal("assert failed: rt.Try(rvTreeRows(\"120000 blob aa\\tlink\\x00\")).Err == nil")
	}
	for _, bad := range []string{"../a", "a/LpT3.txt", "./x", "a/.GIT/b", "a//b", "x.", "file:stream"} {
		if rt.Try(rvPortable(bad)).Err == nil {
			t.Fatal("assert failed: rt.Try(rvPortable(bad)).Err == nil")
		}
	}
}

func Test_ReviewBindingTests_ReviewEvidenceIsExclusiveAndConfinedToScratch(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	root := "/project"
	if err := h.Fs.MakeDirAll(nativeJoin(root, ".scratch")); err != nil {
		t.Fatal(err)
	}
	output := ".scratch/bindings/evidence.json"
	if err := rvEvidence(h, root, output, cockpitNum(1)); err != nil {
		t.Fatal(err)
	}
	if rt.TryUnit(rvEvidence(h, root, output, cockpitNum(2))).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(rvEvidence(h, root, output, cockpitNum(2))).Err == nil")
	}
	v, err := rvLoad(h, nativeJoin(root, output))
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(v, cockpitNum(1)) {
		t.Fatal("assert failed: !rt.Equal(v, cockpitNum(1))")
	}
	for _, bad := range []string{".scratch", ".scratch/../evidence.json", ".scratch-copy/record.json"} {
		if rt.TryUnit(rvEvidence(h, root, bad, jsonx.Value{})).Err == nil {
			t.Fatal("assert failed: rt.TryUnit(rvEvidence(h, root, bad, jsonx.Value{})).Err == nil")
		}
	}
}

func Test_ReviewBindingTests_IncrementalReviewCarriesOnlyDiagnosticsAndRechecksIncompleteOrChangedModes(t *testing.T) {
	previous, err := rvParse([]byte(`{"schema":1,"base":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","head":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","patch_sha256":"cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc","changed_paths":["a.js"],"context":{},"dependencies":{},"files":{"a.js":{"head_blob":"dddddddddddddddddddddddddddddddddddddddd","head_mode":"100644","dependencies":{}}}}`))
	if err != nil {
		t.Fatal(err)
	}
	v, err := rvParse([]byte(`{"file":"a.js","claim":"check","approval":true,"votes":[1]}`))
	if err != nil {
		t.Fatal(err)
	}
	findings := []jsonx.Value{v}
	v2, err := rvIncrementalReview(previous, previous, findings)
	if err != nil {
		t.Fatal(err)
	}
	if boardDisplay(v2, "mode", "") != "reuse" {
		t.Fatal("assert failed: boardDisplay(v2, \"mode\", \"\") != \"reuse\"")
	}
	v3, ok := previous.Get("head")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	current := tourPut(previous, "base", v3)
	current = tourPut(current, "head", cockpitStr(strings.Repeat("e", 40)))
	current = tourPut(current, "changed_paths", modelList([]string{"b.js"}))
	delta, err := rvIncrementalReview(previous, current, findings)
	if err != nil {
		t.Fatal(err)
	}
	if boardDisplay(delta, "mode", "") != "delta" {
		t.Fatal("assert failed: boardDisplay(delta, \"mode\", \"\") != \"delta\"")
	}
	carried := rulesRows(delta, "carry_forward")
	if len(carried) != 1 {
		t.Fatal("assert failed: len(carried) != 1")
	}
	v4, ok2 := carried[0].Get("finding")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	v5, err := rvParse([]byte(`{"file":"a.js","claim":"check"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !evalJSONEqual(v4, v5) {
		t.Fatal("assert failed: !evalJSONEqual(v4, v5)")
	}
	v6, ok3 := carried[0].Get("approval")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v6, jsonx.Bool(false)) {
		t.Fatal("assert failed: !rt.Equal(v6, jsonx.Bool(false))")
	}
	incomplete, err := rvParse([]byte(`{"a.js":{"head_blob":"dddddddddddddddddddddddddddddddddddddddd","dependencies":{}}}`))
	if err != nil {
		t.Fatal(err)
	}
	changed, err := rvParse([]byte(`{"a.js":{"head_blob":"dddddddddddddddddddddddddddddddddddddddd","head_mode":"100755","dependencies":{}}}`))
	if err != nil {
		t.Fatal(err)
	}
	missing, err := rvIncrementalReview(tourPut(previous, "files", incomplete), tourPut(current, "files", incomplete), findings)
	if err != nil {
		t.Fatal(err)
	}
	drift, err := rvIncrementalReview(previous, tourPut(current, "files", changed), findings)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range []jsonx.Value{missing, drift} {
		if len(rulesRows(row, "carry_forward")) != 0 {
			t.Fatal("assert failed: len(rulesRows(row, \"carry_forward\")) != 0")
		}
		v7, ok4 := row.Get("review_paths")
		if !ok4 {
			t.Fatal(rt.NotFound{})
		}
		if !rt.Equal(v7, modelList([]string{"a.js", "b.js"})) {
			t.Fatal("assert failed: !rt.Equal(v7, modelList([]string{\"a.js\", \"b.js\"}))")
		}
	}
	v7, err := rvParse([]byte(`{"compiler":"new"}`))
	if err != nil {
		t.Fatal(err)
	}
	current = tourPut(current, "dependencies", v7)
	v8, err := rvIncrementalReview(previous, current, findings)
	if err != nil {
		t.Fatal(err)
	}
	if boardDisplay(v8, "mode", "") != "full" {
		t.Fatal("assert failed: boardDisplay(v8, \"mode\", \"\") != \"full\"")
	}
	v9, err := rvParse([]byte("{\"b.js\":true}"))
	if err != nil {
		t.Fatal(err)
	}
	current = tourPut(current, "changed_paths", v9)
	if rt.Try(rvIncrementalReview(previous, current, findings)).Err == nil {
		t.Fatal("assert failed: rt.Try(rvIncrementalReview(previous, current, findings)).Err == nil")
	}
}
