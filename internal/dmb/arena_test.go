package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_Arena_ArenaRanksDiscriminatingTestsByStatusPassesAndInputPosition(t *testing.T) {
	base := ArenaTrial{Status: "fail", Cause: new("assertion")}
	report := ArenaReport{Results: rt.Map[string, ArenaTrial]{}, Base: new(rt.Clone(base))}
	report.Results.Insert("a", ArenaTrial{Status: "fail", Passed: new(1)})
	report.Results.Insert("b", ArenaTrial{Status: "pass", Passed: new(2)})
	report.Results.Insert("c", ArenaTrial{Status: "fail", Passed: new(2)})
	report.Results.Insert("d", ArenaTrial{Status: "fail", Passed: new(2)})
	if len(arenaJudge(base, report.Results)) != 0 {
		t.Fatal("assert failed: len(arenaJudge(base, report.Results)) != 0")
	}
	arenaRank([]string{"a", "b", "d", "c"}, &report)
	expected := []string{"b", "d", "c", "a"}
	if !(rt.Equal(report.Ranking, expected) && len(report.Failing) == 3) {
		t.Fatal("assert failed: !(rt.Equal(report.Ranking, expected) && len(report.Failing) == 3)")
	}
	doc, err := jsonx.Parse(arenaJSON(report))
	if err != nil {
		t.Fatal(err)
	}
	v, ok := doc.Get("matrix")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if boardDisplay(v, "b", "") != "pass" {
		t.Fatal("assert failed: boardDisplay(v, \"b\", \"\") != \"pass\"")
	}
	v2, ok2 := doc.Get("base")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if v2.Lookup("executed") != nil {
		t.Fatal("assert failed: v2.Lookup(\"executed\") != nil")
	}
	v3, ok3 := doc.Get("base")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	v4, ok4 := v3.Get("exit_code")
	if !ok4 {
		t.Fatal(rt.NotFound{})
	}
	if !v4.IsNull() {
		t.Fatal("assert failed: !v4.IsNull()")
	}
}

func Test_Arena_ArenaRejectsPassingBaselinesNondiscriminatingTestsAndEdits(t *testing.T) {
	var results rt.Map[string, ArenaTrial]
	results.Insert("a", ArenaTrial{Status: "pass"})
	results.Insert("b", ArenaTrial{Status: "pass"})
	issues := arenaJudge(ArenaTrial{Status: "pass"}, results)
	if !(len(issues) == 2 && strings.HasPrefix(issues[0], "base-passes:") && strings.HasPrefix(issues[1], "test-passes-everywhere:")) {
		t.Fatal("assert failed: !(len(issues) == 2 && strings.HasPrefix(issues[0], \"base-passes:\") && strings.HasPrefix(issues[1], \"test-passes-everywhere:\"))")
	}
	results.Insert("a", ArenaTrial{Status: "no-tests", EditedFiles: []string{"src/a", "src/b"}})
	bad := arenaJudge(ArenaTrial{Status: "fail"}, results)
	if !(len(bad) == 2 && bad[0] == "test-edited-candidate-files: a: src/a, src/b") {
		t.Fatal("assert failed: !(len(bad) == 2 && bad[0] == \"test-edited-candidate-files: a: src/a, src/b\")")
	}
	if bad[1] != "no-tests-executed: a" {
		t.Fatal("assert failed: bad[1] != \"no-tests-executed: a\"")
	}
}

func Test_Arena_ArenaClassifiesCargoFailuresTimeoutAndCompileErrors(t *testing.T) {
	var expected rt.Set[string]
	cargo := "test example ... FAILED\ntest result: FAILED. 0 passed; 1 failed; 0 ignored; 0 measured; 0 filtered out; finished in 0.1s"
	run := arenaClassify("cargo", new(int32(101)), cargo, "tests/x.rs", expected)
	if !(run.Status == "fail" && rt.Equal(run.Cause, new("assertion")) && rt.Equal(run.Passed, new(0))) {
		t.Fatal("assert failed: !(run.Status == \"fail\" && rt.Equal(run.Cause, new(\"assertion\")) && rt.Equal(run.Passed, new(0)))")
	}
	if arenaClassify("cargo", nil, "", "", expected).Status != "timeout" {
		t.Fatal("assert failed: arenaClassify(\"cargo\", nil, \"\", \"\", expected).Status != \"timeout\"")
	}
	if arenaClassify("cargo", new(int32(0)), "running 0 tests", "", expected).Status != "no-tests" {
		t.Fatal("assert failed: arenaClassify(\"cargo\", new(int32(0)), \"running 0 tests\", \"\", expected).Status != \"no-tests\"")
	}
	if !rt.Equal(arenaClassify("cargo", new(int32(101)), "error: could not compile", "", expected).Cause, new("compile")) {
		t.Fatal("assert failed: !rt.Equal(arenaClassify(\"cargo\", new(int32(101)), \"error: could not compile\", \"\", expected).Cause, new(\"compile\"))")
	}
}

func Test_Arena_ArenaSnapshotsDetectAddedRemovedAndChangedPaths(t *testing.T) {
	var before rt.Map[string, string]
	var after rt.Map[string, string]
	before.Insert("a", "old")
	before.Insert("b", "old")
	before.Insert("c", "same")
	after.Insert("b", "new")
	after.Insert("c", "same")
	after.Insert("d", "added")
	var changed rt.Set[string]
	arenaChanged(before, after, &changed)
	expected := []string{"a", "b", "d"}
	if !rt.Equal(slopUnique(changed), expected) {
		t.Fatal("assert failed: !rt.Equal(slopUnique(changed), expected)")
	}
}

func Test_Arena_ArenaDirectoryCopyExcludesCacheScratchAndLinkTargets(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/src/nested/target"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/src/.scratch"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/src/nested/target/tmp", "cache"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/src/.scratch/tmp", "private"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.Write("/src/nested/data", []byte{255, 0, 42}); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.Symlink("/src/nested/data", "/src/link"); err != nil {
		t.Fatal(err)
	}
	original := arenaDigest(h, "/src", arenaSkip)
	if !(original.Len() == 2 && original.Has("link")) {
		t.Fatal("assert failed: !(original.Len() == 2 && original.Has(\"link\"))")
	}
	if err := arenaCopy(h, "/src", "/dst"); err != nil {
		t.Fatal(err)
	}
	copied := arenaDigest(h, "/dst", arenaSkip)
	if copied.Len() != 1 {
		t.Fatal("assert failed: copied.Len() != 1")
	}
	v, ok := copied.Get("nested/data")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	v2, ok2 := original.Get("nested/data")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if v != v2 {
		t.Fatal("assert failed: v != v2")
	}
	v3, err := h.Fs.Exists("/dst/.scratch")
	if err != nil {
		t.Fatal(err)
	}
	if v3 {
		t.Fatal("assert failed: v3")
	}
	v4, err := h.Fs.Exists("/dst/nested/target")
	if err != nil {
		t.Fatal(err)
	}
	if v4 {
		t.Fatal("assert failed: v4")
	}
}
