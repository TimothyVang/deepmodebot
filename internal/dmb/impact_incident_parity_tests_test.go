package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_ImpactIncidentParityTests_ImpactFailureIntakeRejectsExecutableFieldsAndKeepsOnlyProofData(t *testing.T) {
	h := &Host{}
	h.Fs = sys.SystemFs()
	h.Env = sys.SystemEnv()
	event, err := jsonx.Parse(`{"source":"crash","source_id":"first","message":"issue","artifact":{"ok":false}}`)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"authorize", "command", "argv", "runner", "oracle", "project", "harness"} {
		if rt.Try(failureEvent(h, "a", tourPut(event, key, cockpitStr("ignored")))).Err == nil {
			t.Fatal("assert failed: rt.Try(failureEvent(h, \"a\", tourPut(event, key, cockpitStr(\"ignored\")))).Err == nil")
		}
	}
	proof, err := jsonx.Parse(`{"slug":"sample","clean_exit":1,"mutate_exit":2,"able_to_fail_proven":false,"proof_cmd":"private text"}`)
	if err != nil {
		t.Fatal(err)
	}
	row, err := failureAdapt(proof)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(row.Encode(), "private text") {
		t.Fatal("assert failed: strings.Contains(row.Encode(), \"private text\")")
	}
	if boardDisplay(row, "component", "") != "dmb.verify-proof" {
		t.Fatal("assert failed: boardDisplay(row, \"component\", \"\") != \"dmb.verify-proof\"")
	}
	v, _ := row.Get("artifact")
	if regressionJSON(v) != `{"able_to_fail_proven":false,"clean_exit":1,"mutate_exit":2}` {
		t.Fatal("assert failed: regressionJSON(v) != `{\"able_to_fail_proven\":false,\"clean_exit\":1,\"mutate_exit\":2}`")
	}
	if rt.Try(failureAdapt(tourPut(proof, "clean_exit", cockpitNum(0)))).Err == nil {
		t.Fatal("assert failed: rt.Try(failureAdapt(tourPut(proof, \"clean_exit\", cockpitNum(0)))).Err == nil")
	}
	if rt.Try(regressionParse("{\"number\":NaN}")).Err == nil {
		t.Fatal("assert failed: rt.Try(regressionParse(\"{\\\"number\\\":NaN}\")).Err == nil")
	}
	if rt.Try(regressionParse(strings.Repeat(" ", 1048577))).Err == nil {
		t.Fatal("assert failed: rt.Try(regressionParse(strings.Repeat(\" \", 1048577))).Err == nil")
	}
}

func Test_ImpactIncidentParityTests_ImpactFailureRecurrenceRemovesPrivatePathsAndReadsOnlyCommittedWALData(t *testing.T) {
	h := &Host{}
	h.Fs = sys.SystemFs()
	h.Random = sys.LiveRandom()
	h.Env = sys.SystemEnv()
	h.Clock = sys.LiveClock()
	folder, err := rvFixtureRoot(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = h.Fs.RemoveTree(folder)
	}()
	path := nativeJoin(folder, "cases.db")
	db, err := openDB(path, false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		SqliteClose(db)
	}()
	first, err := jsonx.Parse(`{"source":"user_feedback","source_id":"private customer","message":"Crash at C:\\alpha\\app.blood:88 pointer 0xdeadbeef"}`)
	if err != nil {
		t.Fatal(err)
	}
	peer := tourPut(first, "message", cockpitStr("Crash at D:\\beta\\app.blood:99 pointer 0x1234"))
	var a FailureEvent
	var b FailureEvent
	{
		{
			h := h.Clone()
			h.Env = sys.NewEnv()
			v, err := localRepoRoot(h, "")
			if err != nil {
				t.Fatal(err)
			}
			h.Env.Set("DMB_PACKAGE_ROOT", v)
			v2, err := failureEvent(h, "project-a", first)
			if err != nil {
				t.Fatal(err)
			}
			v3, err := failureEvent(h, "project-b", peer)
			if err != nil {
				t.Fatal(err)
			}
			a, b = v2, v3
		}
	}
	if !(a.ID != b.ID && a.Fingerprint == b.Fingerprint) {
		t.Fatal("assert failed: !(a.ID != b.ID && a.Fingerprint == b.Fingerprint)")
	}
	original, err := failureInsert(h, db, a)
	if err != nil {
		t.Fatal(err)
	}
	v, err := failureInsert(h, db, a)
	if err != nil {
		t.Fatal(err)
	}
	if original != v {
		t.Fatal("assert failed: original != v")
	}
	report, err := failureInsert(h, db, b)
	if err != nil {
		t.Fatal(err)
	}
	if !(!strings.Contains(report, "private customer") && !strings.Contains(report, "project-a")) {
		t.Fatal("assert failed: !(!strings.Contains(report, \"private customer\") && !strings.Contains(report, \"project-a\"))")
	}
	fields, err := jsonx.Parse(report)
	if err != nil {
		t.Fatal(err)
	}
	if !mcpBool(fields, "cross_project") {
		t.Fatal("assert failed: !mcpBool(fields, \"cross_project\")")
	}
	if !(boardRenderScore(fields, "projects") == 2 && boardRenderScore(fields, "occurrences") == 2) {
		t.Fatal("assert failed: !(boardRenderScore(fields, \"projects\") == 2 && boardRenderScore(fields, \"occurrences\") == 2)")
	}
	reader, err := openDB(path, true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		SqliteClose(reader)
	}()
	before, err := impactFailureQuery(reader, nil)
	if err != nil {
		t.Fatal(err)
	}
	v2, err := jsonx.Parse(before)
	if err != nil {
		t.Fatal(err)
	}
	if boardRenderScore(v2, "recurring") != 1 {
		t.Fatal("assert failed: boardRenderScore(v2, \"recurring\") != 1")
	}
	if err := execute(db, "BEGIN IMMEDIATE; DELETE FROM events;"); err != nil {
		t.Fatal(err)
	}
	v3, err := impactFailureQuery(reader, nil)
	if err != nil {
		t.Fatal(err)
	}
	if v3 != before {
		t.Fatal("assert failed: v3 != before")
	}
	if err := execute(db, "ROLLBACK; PRAGMA user_version=123"); err != nil {
		t.Fatal(err)
	}
	rejected := false
	if err := failureSchema(db); err != nil {
		switch failure := err.(type) {
		case UsageError:
			rejected = failure.Message == "ValueError"
		case DbError:
			if !false {
				t.Fatal("assert failed: !false")
			}
		}
	}
	if !rejected {
		t.Fatal("assert failed: !rejected")
	}
	v4, err := scalar(db, "PRAGMA user_version")
	if err != nil {
		t.Fatal(err)
	}
	if v4 != 123 {
		t.Fatal("assert failed: v4 != 123")
	}
}
