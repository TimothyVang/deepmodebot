package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_ImpactEvalGradeTests_ImpactEvalTAPGradesBindNamesExitCodeSkippedTestsAndExactUnicodeBytes(t *testing.T) {
	oracle := "test('keep', fn);\ntest('fix', fn);"
	tap := `TAP version 13
ok 1 - keep
ok 2 - fix
1..2
`
	if !mcpBool(impactVerify(oracle, OutcomeTap{Code: 0, Stdout: tap}), "oracle_passed") {
		t.Fatal("assert failed: !mcpBool(impactVerify(oracle, OutcomeTap{Code: 0, Stdout: tap}), \"oracle_passed\")")
	}
	for _, name := range []string{"other", "keep", "fix # SKIP", "fix # TODO"} {
		row := impactVerify(oracle, OutcomeTap{Code: 0, Stdout: rt.Replace(tap, "fix", name)})
		if mcpBool(row, "oracle_passed") {
			t.Fatal("assert failed: mcpBool(row, \"oracle_passed\")")
		}
	}
	if mcpBool(impactVerify(oracle, OutcomeTap{Code: 1, Stdout: tap}), "oracle_passed") {
		t.Fatal("assert failed: mcpBool(impactVerify(oracle, OutcomeTap{Code: 1, Stdout: tap}), \"oracle_passed\")")
	}
	raw := rt.Replace(rt.Replace(tap, "keep", "café 😀"), "\n", "\r\n")
	grade := impactVerify(rt.Replace(oracle, "keep", "café 😀"), OutcomeTap{Code: 0, Stdout: raw})
	if !mcpBool(grade, "oracle_passed") {
		t.Fatal("assert failed: !mcpBool(grade, \"oracle_passed\")")
	}
	if boardDisplay(grade, "tap_sha256", "") != reviewScoreDigest(cockpitStr(raw)) {
		t.Fatal("assert failed: boardDisplay(grade, \"tap_sha256\", \"\") != reviewScoreDigest(cockpitStr(raw))")
	}
}

func Test_ImpactEvalGradeTests_ImpactEvalPreflightRequiresARedRepairGreenMaintenanceAndAPassingReference(t *testing.T) {
	keep := "case preserves existing behavior"
	fix := "case meets requested behavior"
	oracle := "test('" + keep + "', fn);\ntest('" + fix + "', fn);"
	good := OutcomeTap{Code: 0, Stdout: "TAP version 13\nok 1 - " + keep + "\nok 2 - " + fix + "\n1..2\n"}
	bad := OutcomeTap{Code: 1, Stdout: rt.Replace(good.Stdout, "ok 2", "not ok 2")}
	if _, err := impactControl(oracle, bad, good); err != nil {
		t.Fatal(err)
	}
	if rt.Try(impactControl(oracle, good, good)).Err == nil {
		t.Fatal("assert failed: rt.Try(impactControl(oracle, good, good)).Err == nil")
	}
	if rt.Try(impactControl(oracle, bad, bad)).Err == nil {
		t.Fatal("assert failed: rt.Try(impactControl(oracle, bad, bad)).Err == nil")
	}
	if rt.Try(impactControl(rt.Replace(oracle, keep, "other"), bad, good)).Err == nil {
		t.Fatal("assert failed: rt.Try(impactControl(rt.Replace(oracle, keep, \"other\"), bad, good)).Err == nil")
	}
	if rt.Try(impactControl(oracle, OutcomeTap{Code: 124, Stdout: bad.Stdout}, good)).Err == nil {
		t.Fatal("assert failed: rt.Try(impactControl(oracle, OutcomeTap{Code: 124, Stdout: bad.Stdout}, good)).Err == nil")
	}
	for _, changed := range []string{rt.Replace(bad.Stdout, "ok 1", "not ok 1"), rt.Replace(bad.Stdout, keep, "other"), rt.Replace(bad.Stdout, fix, fix+" # SKIP"), rt.Replace(bad.Stdout, "1..2", "1..3")} {
		if rt.Try(impactControl(oracle, OutcomeTap{Code: 1, Stdout: changed}, good)).Err == nil {
			t.Fatal("assert failed: rt.Try(impactControl(oracle, OutcomeTap{Code: 1, Stdout: changed}, good)).Err == nil")
		}
	}
}

func Test_ImpactEvalGradeTests_ImpactEvalSavedTAPRegradesAWholeBatchBeforeReturningAnyRecords(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	oracle := "test('keep', fn);\ntest('fix', fn);"
	tap := `TAP version 13
ok 1 - keep
ok 2 - fix
1..2
`
	grade := impactVerify(oracle, OutcomeTap{Code: 0, Stdout: tap})
	var oracles rt.Map[string, string]
	oracles.Insert("case", oracle)
	for _, id := range []string{"a001", "a999"} {
		folder := "/repo/.scratch/" + id
		if err := h.Fs.MakeDirAll(folder); err != nil {
			t.Fatal(err)
		}
		if err := h.Fs.WriteText(folder+"/started.json", cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "attempt", B: cockpitStr(id)}}).Encode()); err != nil {
			t.Fatal(err)
		}
		abandoned, _, err := impactReadAttempt(h, "/repo", ".scratch/"+id, oracles)
		if err != nil {
			t.Fatal(err)
		}
		if boardDisplay(abandoned, "status", "") != "abandoned" {
			t.Fatal("assert failed: boardDisplay(abandoned, \"status\", \"\") != \"abandoned\"")
		}
		row := tourPut(grade, "attempt", cockpitStr(id))
		row = tourPut(row, "manifest", cockpitStr("pin"))
		row = tourPut(row, "task", cockpitStr("case"))
		if err := h.Fs.WriteText(folder+"/verification.tap", tap); err != nil {
			t.Fatal(err)
		}
		if err := h.Fs.WriteText(folder+"/result.json", row.Encode()); err != nil {
			t.Fatal(err)
		}
		saved, _, err := impactReadAttempt(h, "/repo", ".scratch/"+id, oracles)
		if err != nil {
			t.Fatal(err)
		}
		if boardDisplay(saved, "tap_sha256", "") != reviewScoreDigest(cockpitStr(tap)) {
			t.Fatal("assert failed: boardDisplay(saved, \"tap_sha256\", \"\") != reviewScoreDigest(cockpitStr(tap))")
		}
	}
	note, err := jsonx.Parse(`{"manifest":"pin","attempt":"a001","active_seconds":0,"review_seconds":0,"rework_seconds":0,"correction_turns":0,"interventions":0}`)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/.scratch/a001/effort.json", note.Encode()); err != nil {
		t.Fatal(err)
	}
	_, effort, err := impactReadAttempt(h, "/repo", ".scratch/a001", oracles)
	if err != nil {
		t.Fatal(err)
	}
	found := effort
	if found == nil {
		found = new(jsonx.Value{})
	}
	var savedNote jsonx.Value = *found
	if len(ompKeys(savedNote)) != 5 {
		t.Fatal("assert failed: len(ompKeys(savedNote)) != 5")
	}
	for _, key := range impactFields {
		v, ok := savedNote.Get(key)
		if !ok {
			t.Fatal(rt.NotFound{})
		}
		if !rt.Equal(v, cockpitNum(0)) {
			t.Fatal("assert failed: !rt.Equal(v, cockpitNum(0))")
		}
	}
	if err := h.Fs.WriteText("/repo/.scratch/a001/effort.json", rt.Replace(note.Encode(), "a001", "a000")); err != nil {
		t.Fatal(err)
	}
	result := rt.Try2(impactReadAttempt(h, "/repo", ".scratch/a001", oracles))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "effort identity changed") {
		t.Fatal("assert failed: !(ok && failure.Message == \"effort identity changed\")")
	}
	if err := h.Fs.WriteText("/repo/.scratch/a001/effort.json", note.Encode()); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/.scratch/a001/verification.tap", rt.Replace(tap, "ok 2", "not ok 2")); err != nil {
		t.Fatal(err)
	}
	result2 := rt.Try2(impactReadAttempt(h, "/repo", ".scratch/a001", oracles))
	if result2.Err == nil {
		t.Fatal("assert failed: result2.Err == nil")
	}
	failure2, ok2 := result2.Err.(UsageError)
	if !(ok2 && failure2.Message == "altered verifier output") {
		t.Fatal("assert failed: !(ok2 && failure2.Message == \"altered verifier output\")")
	}
	if err := h.Fs.WriteText("/repo/.scratch/a001/verification.tap", tap+"\n"); err != nil {
		t.Fatal(err)
	}
	if !mcpBool(impactVerify(oracle, OutcomeTap{Code: 0, Stdout: tap + "\n"}), "oracle_passed") {
		t.Fatal("assert failed: !mcpBool(impactVerify(oracle, OutcomeTap{Code: 0, Stdout: tap + \"\\n\"}), \"oracle_passed\")")
	}
	packet, err := jsonx.Parse(`{"action":"read_attempts","folders":[".scratch/a999",".scratch/a001"],"oracles":{"case":"test('keep', fn);\ntest('fix', fn);","unused":"test('unused', fn)"}}`)
	if err != nil {
		t.Fatal(err)
	}
	result3 := rt.Try(impactGrade(h, "/repo", packet))
	if result3.Err == nil {
		t.Fatal("assert failed: result3.Err == nil")
	}
	failure3, ok3 := result3.Err.(UsageError)
	if !(ok3 && failure3.Message == "altered verifier output") {
		t.Fatal("assert failed: !(ok3 && failure3.Message == \"altered verifier output\")")
	}
	if err := h.Fs.WriteText("/repo/.scratch/a001/result.json", `{"attempt":"a001","status":null}`); err != nil {
		t.Fatal(err)
	}
	result4 := rt.Try2(impactReadAttempt(h, "/repo", ".scratch/a001", oracles))
	if result4.Err == nil {
		t.Fatal("assert failed: result4.Err == nil")
	}
	failure4, ok4 := result4.Err.(UsageError)
	if !(ok4 && failure4.Message == "invalid stored attempt status") {
		t.Fatal("assert failed: !(ok4 && failure4.Message == \"invalid stored attempt status\")")
	}
}

func Test_ImpactEvalGradeTests_ImpactEvalMaterializationPreservesUnicodeAndMixedLineEndings(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	task, err := jsonx.Parse(`{"files":{"source.mjs":"const label = \"café\";\n","nested/crlf.mjs":"let n = 3;\r\n"}}`)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/run"); err != nil {
		t.Fatal(err)
	}
	if err := impactMaterialize(h, "/run", task, false); err != nil {
		t.Fatal(err)
	}
	v, err := h.Fs.ReadText("/run/project/source.mjs")
	if err != nil {
		t.Fatal(err)
	}
	if v != "const label = \"café\";\n" {
		t.Fatal("assert failed: v != \"const label = \\\"café\\\";\\n\"")
	}
	v2, err := h.Fs.ReadText("/run/project/nested/crlf.mjs")
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "let n = 3;\r\n" {
		t.Fatal("assert failed: v2 != \"let n = 3;\\r\\n\"")
	}
}

func Test_ImpactEvalGradeTests_ImpactEvalHelperSessionsContributeRetriesDenialsAndTokenCompleteness(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo/run/sessions/helper"); err != nil {
		t.Fatal(err)
	}
	log := "/repo/run/sessions/helper/log.jsonl"
	mainValue := "/repo/run/events.jsonl"
	if err := h.Fs.WriteText(mainValue, `{"type":"tool_denied"}`); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(log, `{"type":"auto_retry_start"}`); err != nil {
		t.Fatal(err)
	}
	unknown, err := jsonx.Parse(`{"retries":1,"tool_denials":1,"tokens":null}`)
	if err != nil {
		t.Fatal(err)
	}
	v, err := impactTrace(h, "/repo", []string{"run"})
	if err != nil {
		t.Fatal(err)
	}
	v2, ok := v.At(4)
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !evalJSONEqual(v2, unknown) {
		t.Fatal("assert failed: !evalJSONEqual(v2, unknown)")
	}
	if err := h.Fs.WriteText(mainValue, `{"type":"message_end","message":{"role":"assistant","usage":{"totalTokens":70}}}`); err != nil {
		t.Fatal(err)
	}
	helper := `{"type":"message_end","message":{"role":"assistant","usage":{"input":10,"output":5,"cacheRead":20}}}`
	if err := h.Fs.WriteText(log, helper); err != nil {
		t.Fatal(err)
	}
	v3, err := impactTrace(h, "/repo", []string{"run"})
	if err != nil {
		t.Fatal(err)
	}
	v4, ok2 := v3.At(4)
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	v5, ok3 := v4.Get("tokens")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v5, cockpitNum(105)) {
		t.Fatal("assert failed: !rt.Equal(v5, cockpitNum(105))")
	}
	if err := h.Fs.WriteText(log, helper+`
not json
{"type":"retry_start"}
{"type":"permission_denied"}
`); err != nil {
		t.Fatal(err)
	}
	v6, err := impactTrace(h, "/repo", []string{"run"})
	if err != nil {
		t.Fatal(err)
	}
	v7, ok4 := v6.At(4)
	if !ok4 {
		t.Fatal(rt.NotFound{})
	}
	if !evalJSONEqual(v7, unknown) {
		t.Fatal("assert failed: !evalJSONEqual(v7, unknown)")
	}
	if err := h.Fs.WriteText(log, `{"type":"message_end","message":{"role":"assistant","usage":{}}}`); err != nil {
		t.Fatal(err)
	}
	v8, err := impactTrace(h, "/repo", []string{"run"})
	if err != nil {
		t.Fatal(err)
	}
	v9, ok5 := v8.At(4)
	if !ok5 {
		t.Fatal(rt.NotFound{})
	}
	v10, ok6 := v9.Get("tokens")
	if !ok6 {
		t.Fatal(rt.NotFound{})
	}
	if !v10.IsNull() {
		t.Fatal("assert failed: !v10.IsNull()")
	}
}
