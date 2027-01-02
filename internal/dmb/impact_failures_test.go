package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_ImpactFailures_ImpactFailuresRoutesAndRepeatedOptionsRetainTheFinalValue(t *testing.T) {
	if !impactFailuresReadRoute([]string{"--store=one", "--store", "two", "summary"}) {
		t.Fatal("assert failed: !impactFailuresReadRoute([]string{\"--store=one\", \"--store\", \"two\", \"summary\"})")
	}
	if !impactFailuresReadRoute([]string{"task", "--help"}) {
		t.Fatal("assert failed: !impactFailuresReadRoute([]string{\"task\", \"--help\"})")
	}
	if impactFailuresReadRoute([]string{"--store", "--bad", "summary"}) {
		t.Fatal("assert failed: impactFailuresReadRoute([]string{\"--store\", \"--bad\", \"summary\"})")
	}
	if impactFailuresReadRoute([]string{"--store=db", "record"}) {
		t.Fatal("assert failed: impactFailuresReadRoute([]string{\"--store=db\", \"record\"})")
	}
	value, i := impactFailureOption([]string{"--task", "first", "--task=-second"}, 0, "--task")
	if !(i == 3 && rt.Or(value, "") == "-second") {
		t.Fatal("assert failed: !(i == 3 && rt.Or(value, \"\") == \"-second\")")
	}
}

func Test_ImpactFailures_ImpactFailuresHelpMissingStoresAndInvalidTaskArguments(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	help, out, _ := impactFailures(h, ".", []string{"task", "--help"})
	if !(help == 0 && out == impactFailuresUsage) {
		t.Fatal("assert failed: !(help == 0 && out == impactFailuresUsage)")
	}
	invalid, _, usage := impactFailures(h, ".", []string{"--store=db", "task", "--task", "-bad"})
	if !(invalid == 2 && usage == impactFailuresUsage) {
		t.Fatal("assert failed: !(invalid == 2 && usage == impactFailuresUsage)")
	}
	ok, summary, _ := impactFailures(h, ".", []string{"--store=db", "summary"})
	if !(ok == 0 && summary == "{\"confirmed\":0,\"counterexamples\":0,\"cross_project\":0,\"escaped_defects\":0,\"events\":0,\"recurring\":0,\"regressions\":0}\n") {
		t.Fatal("assert failed: !(ok == 0 && summary == \"{\\\"confirmed\\\":0,\\\"counterexamples\\\":0,\\\"cross_project\\\":0,\\\"escaped_defects\\\":0,\\\"events\\\":0,\\\"recurring\\\":0,\\\"regressions\\\":0}\\n\")")
	}
	code, _, errValue := impactFailures(h, ".", []string{"--store", "db", "task", "--task=1"})
	if !(code == 2 && errValue == "{\"error\":\"FileNotFoundError\",\"operation\":\"task\"}\n") {
		t.Fatal("assert failed: !(code == 2 && errValue == \"{\\\"error\\\":\\\"FileNotFoundError\\\",\\\"operation\\\":\\\"task\\\"}\\n\")")
	}
}

func Test_ImpactFailures_ImpactFailureQueriesAggregateSignaturesAndSortRelatedCounterexamples(t *testing.T) {
	db, err := openDB(":memory:", false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		SqliteClose(db)
	}()
	if rt.Try(impactFailureQuery(db, nil)).Err == nil {
		t.Fatal("assert failed: rt.Try(impactFailureQuery(db, nil)).Err == nil")
	}
	if err := execute(db, `PRAGMA user_version=1;
            CREATE TABLE events(id, fingerprint, project, producer);
            CREATE TABLE tasks(id, red, green);
            CREATE TABLE escapes(task);
            CREATE TABLE counterexamples(task, fingerprint);
            INSERT INTO events VALUES ('a','x','p','live'),('b','x','q',''),('c','y','q','');
            INSERT INTO tasks VALUES ('a','r','g'),('b','r',NULL),('c',NULL,NULL);
            INSERT INTO escapes VALUES ('a'),('a');
            INSERT INTO counterexamples VALUES ('b','x'),('a','x'),('c','y');`); err != nil {
		t.Fatal(err)
	}
	v, err := impactFailureQuery(db, nil)
	if err != nil {
		t.Fatal(err)
	}
	if v != `{"confirmed":2,"counterexamples":3,"cross_project":1,"escaped_defects":1,"events":3,"recurring":1,"regressions":1}` {
		t.Fatal("assert failed: v != `{\"confirmed\":2,\"counterexamples\":3,\"cross_project\":1,\"escaped_defects\":1,\"events\":3,\"recurring\":1,\"regressions\":1}`")
	}
	v2, err := impactFailureQuery(db, new("a"))
	if err != nil {
		t.Fatal(err)
	}
	if v2 != `{"counterexamples":["a","b"],"coverage":"live-artifact-contract","cross_project":true,"fingerprint":"x","occurrences":2,"projects":2,"recurring":true,"status":"green","task":"a"}` {
		t.Fatal("assert failed: v2 != `{\"counterexamples\":[\"a\",\"b\"],\"coverage\":\"live-artifact-contract\",\"cross_project\":true,\"fingerprint\":\"x\",\"occurrences\":2,\"projects\":2,\"recurring\":true,\"status\":\"green\",\"task\":\"a\"}`")
	}
	v3, err := impactFailureQuery(db, new("b"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(v3, `"status":"confirmed"`) {
		t.Fatal("assert failed: !strings.Contains(v3, `\"status\":\"confirmed\"`)")
	}
	v4, err := impactFailureQuery(db, new("c"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(v4, `"status":"triage"`) {
		t.Fatal("assert failed: !strings.Contains(v4, `\"status\":\"triage\"`)")
	}
	if rt.Try(impactFailureQuery(db, new("unknown"))).Err == nil {
		t.Fatal("assert failed: rt.Try(impactFailureQuery(db, new(\"unknown\"))).Err == nil")
	}
}
