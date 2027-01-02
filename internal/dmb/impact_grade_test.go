package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_ImpactGrade_ImpactGradeComparesControlsByIdentityAndRequiresRealExecutions(t *testing.T) {
	oracle := `test('a preserves existing behavior', fn);
 test(
  "b meets requested behavior", fn)`
	before := OutcomeTap{Code: 1, Stdout: "ok 1 - a preserves existing behavior\nnot ok 2 - b meets requested behavior\n1..2"}
	after := OutcomeTap{Code: 0, Stdout: "ok 1 - b meets requested behavior\nok 2 - a preserves existing behavior\n1..2"}
	controls, err := impactControl(oracle, before, after)
	if err != nil {
		t.Fatal(err)
	}
	v, ok := controls.Get("original")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if mcpBool(v, "b meets requested behavior") {
		t.Fatal("assert failed: mcpBool(v, \"b meets requested behavior\")")
	}
	v2, ok2 := controls.Get("reference")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if !mcpBool(v2, "b meets requested behavior") {
		t.Fatal("assert failed: !mcpBool(v2, \"b meets requested behavior\")")
	}
	if !mcpBool(impactVerify(oracle, after), "oracle_passed") {
		t.Fatal("assert failed: !mcpBool(impactVerify(oracle, after), \"oracle_passed\")")
	}
	if mcpBool(impactVerify(oracle, before), "oracle_passed") {
		t.Fatal("assert failed: mcpBool(impactVerify(oracle, before), \"oracle_passed\")")
	}
	skip := OutcomeTap{Code: 1, Stdout: "ok 1 - a preserves existing behavior\nok 2 - b meets requested behavior # SKIP\n1..2"}
	result := rt.Try(impactControl(oracle, skip, after))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok3 := result.Err.(UsageError)
	if !(ok3 && failure.Message == "incomplete, malformed or inconsistent control") {
		t.Fatal("assert failed: !(ok3 && failure.Message == \"incomplete, malformed or inconsistent control\")")
	}
}

func Test_ImpactGrade_ImpactReadAttemptsVerifiesIdentityAbandonmentAndStoredTAPFields(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	root := "/repo"
	rel := ".scratch/id"
	dir := nativeJoin(root, rel)
	if err := h.Fs.MakeDirAll(dir); err != nil {
		t.Fatal(err)
	}
	started := `{"attempt":"id","manifest":"v1","task":"t"}`
	if err := h.Fs.WriteText(nativeJoin(dir, "started.json"), started); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(nativeJoin(dir, "effort.json"), `{"attempt":"id","manifest":"v1","count":4}`); err != nil {
		t.Fatal(err)
	}
	var oracles rt.Map[string, string]
	oracles.Insert("t", "test('a',fn)\ntest('b',fn)")
	abandoned, effort, err := impactReadAttempt(h, root, rel, oracles)
	if err != nil {
		t.Fatal(err)
	}
	if boardDisplay(abandoned, "status", "") != "abandoned" {
		t.Fatal("assert failed: boardDisplay(abandoned, \"status\", \"\") != \"abandoned\"")
	}
	found := effort
	if found == nil {
		found = new(jsonx.Value{})
	}
	if found.Encode() != "{\"count\":4}" {
		t.Fatal("assert failed: found.Encode() != \"{\\\"count\\\":4}\"")
	}
	row := `{"attempt":"id","manifest":"v1","task":"t","status":"passed","verifier_exit":0}`
	if err := h.Fs.WriteText(nativeJoin(dir, "result.json"), row); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(nativeJoin(dir, "verification.tap"), "ok 1 - a\nok 2 - b\n1..2"); err != nil {
		t.Fatal(err)
	}
	result := rt.Try2(impactReadAttempt(h, root, rel, oracles))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "altered verifier output") {
		t.Fatal("assert failed: !(ok && failure.Message == \"altered verifier output\")")
	}
	verified := `{"attempt":"id","manifest":"v1","task":"t","status":"passed","verifier_exit":0,"oracle_passed":true,"observed":["a","b"],"tap_sha256":"43f1d194b5962ed3dd2c9cb17ec3f11869882708a69ac2e3a5c5d7d712e0a682"}`
	if err := h.Fs.WriteText(nativeJoin(dir, "result.json"), verified); err != nil {
		t.Fatal(err)
	}
	record, _, err := impactReadAttempt(h, root, rel, oracles)
	if err != nil {
		t.Fatal(err)
	}
	if boardDisplay(record, "status", "") != "passed" {
		t.Fatal("assert failed: boardDisplay(record, \"status\", \"\") != \"passed\"")
	}
	result2 := rt.Try(impactEvidenceDirectory(h, root, ".scratch/../outside"))
	if result2.Err == nil {
		t.Fatal("assert failed: result2.Err == nil")
	}
	failure2, ok2 := result2.Err.(UsageError)
	if !(ok2 && failure2.Message == "invalid evidence path component") {
		t.Fatal("assert failed: !(ok2 && failure2.Message == \"invalid evidence path component\")")
	}
}
