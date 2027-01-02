package dmb

import (
	"strconv"
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func TestLearnerPreservesNewerSolutions(t *testing.T) {
	h := &Host{Host: sys.Host{Clock: sys.FixedClock()}}
	db, err := openDB(":memory:", false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { SqliteClose(db) })
	if err := execute(db, learnSchema); err != nil {
		t.Fatal(err)
	}
	if err := execute(db, `INSERT INTO turns VALUES
		(1,'a','omp','s','/r','2026-12-01','why do you keep stopping','sorry','b',1,'new'),
		(2,'b','omp','s','/r','2026-12-02','the stop check fixed it','ok','b2',1,'new'),
		(3,'c','antigravity','t','/r','2026-11-01','asking twice fixed it','ok','b3',1,'new'),
		(4,'d','omp','u','/r','2026-12-09','the task list fixed it','ok','b4',1,'new')`); err != nil {
		t.Fatal(err)
	}
	item := LearnFoundCase{Title: "Stops early", Solution: "stop check", Evidence: []LearnQuote{
		{Turn: 1, Kind: "struggle", Quote: "you keep stopping"},
		{Turn: 2, Kind: "fix", Quote: "the stop check fixed it"},
	}}
	if err := learnStoreCase(h, db, item); err != nil {
		t.Fatal(err)
	}
	item.ID, item.Solution = 1, "ask twice"
	item.Evidence = []LearnQuote{{Turn: 3, Kind: "fix", Quote: "asking twice fixed it"}}
	if err := learnStoreCase(h, db, item); err != nil {
		t.Fatal(err)
	}
	const state = "SELECT solution||':'||(SELECT count(*) FROM evidence) FROM cases"
	if got, err := learnText(db, state, nil); err != nil || got != "stop check:3" {
		t.Fatalf("late older evidence: %q, %v", got, err)
	}
	item.Solution = "task list"
	item.Evidence = []LearnQuote{{Turn: 4, Kind: "fix", Quote: "the task list fixed it"}}
	if err := learnStoreCase(h, db, item); err != nil {
		t.Fatal(err)
	}
	if got, err := learnText(db, state, nil); err != nil || got != "task list:4" {
		t.Fatalf("new evidence: %q, %v", got, err)
	}
}

func Test_LearnReview_ALessonIsWordedFromItsWholeCaseAndThenLeftAlone(t *testing.T) {
	h := &Host{}
	h.Clock = sys.FixedClock()
	db, err := openDB(":memory:", false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		SqliteClose(db)
	}()
	if err := execute(db, learnSchema); err != nil {
		t.Fatal(err)
	}
	if err := execute(db, "INSERT INTO cases VALUES(1,'t','s','c','open','','')"); err != nil {
		t.Fatal(err)
	}
	for i := range 65 {
		day := int64(10 + i)
		if err := executeBound(db, "INSERT INTO turns VALUES(?1,?1,'omp',?1,'/r',?1,'p','r',?1,1,'read')", []Param{ParamInteger{day}}); err != nil {
			t.Fatal(err)
		}
		if err := executeBound(db, "INSERT INTO evidence VALUES(1,?1,'struggle',?2)", []Param{ParamInteger{day}, ParamText{"quote " + strconv.FormatInt(day, 10)}}); err != nil {
			t.Fatal(err)
		}
	}
	quotes, err := learnCaseQuotes(db, 1)
	if err != nil {
		t.Fatal(err)
	}
	if !(strings.Contains(quotes, "quote 74") && strings.Contains(quotes, "quote 11") && len(rt.Lines(quotes)) <= 31) {
		t.Fatal("assert failed: !(strings.Contains(quotes, \"quote 74\") && strings.Contains(quotes, \"quote 11\") && len(rt.Lines(quotes)) <= 31)")
	}
	if err := execute(db, "INSERT INTO lessons(id,case_id,text,triggers,scope,state,created) VALUES(1,1,'narrow draft text','[]','everywhere','draft',''),(2,1,'another draft text','[]','everywhere','draft','')"); err != nil {
		t.Fatal(err)
	}
	answer := LearnWordings{Lessons: []LearnWording{LearnWording{Lesson: 1, Text: "Finish every part before you stop.", Triggers: []string{"Finish  it", "a"}}, LearnWording{Lesson: 2, Text: "", Triggers: []string{}}}}
	if err := learnStoreWording(db, 1, answer, "draft", "worded"); err != nil {
		t.Fatal(err)
	}
	if err := learnStoreWording(db, 2, answer, "draft", "worded"); err != nil {
		t.Fatal(err)
	}
	v, err := learnText(db, "SELECT group_concat(state||text||triggers,'|') FROM (SELECT * FROM lessons ORDER BY id)", []Param{})
	if err != nil {
		t.Fatal(err)
	}
	if v != "wordedFinish every part before you stop.[\"finish it\"]|rejectedanother draft text[]" {
		t.Fatal("assert failed: v != \"wordedFinish every part before you stop.[\\\"finish it\\\"]|rejectedanother draft text[]\"")
	}
	item := LearnFoundCase{
		ID:       1,
		Title:    "t",
		Struggle: "s",
		Cause:    "c",
		Solution: "",
		Lesson:   "Something narrow from the newest chat.",
		Triggers: []string{},
		Scope:    "everywhere",
		Always:   false,
		Risky:    false,
		Evidence: []LearnQuote{},
	}
	if err := learnStoreLesson(h, db, 1, item); err != nil {
		t.Fatal(err)
	}
	v2, err := learnCount(db, "SELECT count(*) FROM lessons WHERE state='draft'", []Param{})
	if err != nil {
		t.Fatal(err)
	}
	if v2 != 0 {
		t.Fatal("assert failed: v2 != 0")
	}
}

func Test_LearnReview_ALessonTheScepticSkippedIsNotAskedAboutAgain(t *testing.T) {
	verdict := learnVerdictFor(LearnVerdicts{Verdicts: []LearnVerdict{}}, 7)
	if !(verdict.Lesson == 7 && !verdict.Real && !verdict.Safe) {
		t.Fatal("assert failed: !(verdict.Lesson == 7 && !verdict.Real && !verdict.Safe)")
	}
	if learnJudgedState(verdict, "worded") != "rejected" {
		t.Fatal("assert failed: learnJudgedState(verdict, \"worded\") != \"rejected\"")
	}
}

func Test_LearnReview_ALessonThatGoesTooFarIsRewrittenOnceAndASecondNoIsFinal(t *testing.T) {
	verdict := LearnVerdict{Lesson: 1, Real: true, General: true, Safe: false, Risky: true, Conflict: "", Reason: "too broad"}
	if learnJudgedState(verdict, "worded") != "objected" {
		t.Fatal("assert failed: learnJudgedState(verdict, \"worded\") != \"objected\"")
	}
	if learnJudgedState(verdict, "reworded") != "rejected" {
		t.Fatal("assert failed: learnJudgedState(verdict, \"reworded\") != \"rejected\"")
	}
	verdict.Safe = true
	if learnJudgedState(verdict, "reworded") != "checked" {
		t.Fatal("assert failed: learnJudgedState(verdict, \"reworded\") != \"checked\"")
	}
	verdict.Conflict = "Verification"
	if learnJudgedState(verdict, "reworded") != "rejected" {
		t.Fatal("assert failed: learnJudgedState(verdict, \"reworded\") != \"rejected\"")
	}
	db, err := openDB(":memory:", false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		SqliteClose(db)
	}()
	if err := execute(db, learnSchema); err != nil {
		t.Fatal(err)
	}
	if err := execute(db, "INSERT INTO cases VALUES(1,'t','s','c','open','','')"); err != nil {
		t.Fatal(err)
	}
	if err := execute(db, "INSERT INTO lessons(id,case_id,text,triggers,scope,state,reason,risky,created) VALUES(1,1,'old words here','[]','everywhere','objected','too broad',1,''),(2,1,'other old words','[]','everywhere','objected','cannot be met',1,'')"); err != nil {
		t.Fatal(err)
	}
	answer := LearnWordings{Lessons: []LearnWording{LearnWording{Lesson: 1, Text: "Narrower words that fit.", Triggers: []string{}}}}
	for id := 1; id < 3; id++ {
		if err := learnStoreWording(db, int64(id), answer, "objected", "reworded"); err != nil {
			t.Fatal(err)
		}
	}
	v, err := learnText(db, "SELECT group_concat(state||text||risky||reason,'|') FROM (SELECT * FROM lessons ORDER BY id)", []Param{})
	if err != nil {
		t.Fatal(err)
	}
	if v != "rewordedNarrower words that fit.0too broad|rejectedother old words1cannot be met" {
		t.Fatal("assert failed: v != \"rewordedNarrower words that fit.0too broad|rejectedother old words1cannot be met\"")
	}
}

func Test_LearnReview_InventedQuotesAreDroppedAndTheStateFollowsTheOrderOfEvents(t *testing.T) {
	h := &Host{}
	h.Clock = sys.FixedClock()
	db, err := openDB(":memory:", false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		SqliteClose(db)
	}()
	if err := execute(db, learnSchema); err != nil {
		t.Fatal(err)
	}
	if err := execute(db, "INSERT INTO turns VALUES(1,'a','omp','s','/r','2026-01-01','why do you KEEP  stopping','sorry','b',1,'new'),(2,'b','omp','s','/r','2026-01-02','ok','changed the stop check','b2',1,'new'),(3,'c','omp','s','/r','2026-01-03','it works now','good','b3',1,'new'),(4,'d','omp','t','/r','2026-01-04','it stops again','hm','b4',1,'new')"); err != nil {
		t.Fatal(err)
	}
	item := LearnFoundCase{
		ID:       0,
		Title:    "Stops early",
		Struggle: "s",
		Cause:    "c",
		Solution: "",
		Lesson:   "Keep working until every part is done.",
		Triggers: []string{"Finish"},
		Scope:    "everywhere",
		Always:   false,
		Risky:    false,
		Evidence: []LearnQuote{LearnQuote{Turn: 1, Kind: "struggle", Quote: "you keep stopping"}, LearnQuote{Turn: 1, Kind: "fix", Quote: "never said this"}},
	}
	if err := learnStoreCase(h, db, item); err != nil {
		t.Fatal(err)
	}
	v, err := learnText(db, "SELECT state||(SELECT count(*) FROM evidence) FROM cases", []Param{})
	if err != nil {
		t.Fatal(err)
	}
	if v != "open1" {
		t.Fatal("assert failed: v != \"open1\"")
	}
	item.ID = 1
	item.Evidence = []LearnQuote{LearnQuote{Turn: 2, Kind: "fix", Quote: "changed the stop check"}, LearnQuote{Turn: 3, Kind: "proof", Quote: "it works now"}}
	if err := learnStoreCase(h, db, item); err != nil {
		t.Fatal(err)
	}
	v2, err := learnText(db, "SELECT state FROM cases", []Param{})
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "solved" {
		t.Fatal("assert failed: v2 != \"solved\"")
	}
	v3, err := learnCount(db, "SELECT count(*) FROM lessons", []Param{})
	if err != nil {
		t.Fatal(err)
	}
	if v3 != 1 {
		t.Fatal("assert failed: v3 != 1")
	}
	if err := execute(db, "UPDATE lessons SET state='live',live_at='2026-01-03T12',reason='allowed by the user'; UPDATE turns SET state='read'"); err != nil {
		t.Fatal(err)
	}
	item.Evidence = []LearnQuote{LearnQuote{Turn: 4, Kind: "struggle", Quote: "it stops again"}}
	if err := learnStoreCase(h, db, item); err != nil {
		t.Fatal(err)
	}
	v4, err := learnText(db, "SELECT c.state||l.live_at||l.reason FROM cases c JOIN lessons l", []Param{})
	if err != nil {
		t.Fatal(err)
	}
	if v4 != "reopened2026-01-03T12allowed by the user" {
		t.Fatal("assert failed: v4 != \"reopened2026-01-03T12allowed by the user\"")
	}
	use, err := learnUse(db, 1)
	if err != nil {
		t.Fatal(err)
	}
	if !(use.Before == 1 && use.BeforeAll == 1 && use.Since == 1 && use.SinceAll == 1) {
		t.Fatal("assert failed: !(use.Before == 1 && use.BeforeAll == 1 && use.Since == 1 && use.SinceAll == 1)")
	}
}

func Test_LearnReview_ACaseWithoutThePersonSOwnWordsIsNotStored(t *testing.T) {
	h := &Host{}
	h.Clock = sys.FixedClock()
	db, err := openDB(":memory:", false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		SqliteClose(db)
	}()
	if err := execute(db, learnSchema); err != nil {
		t.Fatal(err)
	}
	if err := execute(db, "INSERT INTO turns VALUES(1,'a','omp','s','/r','2026-01-01','hello','the build failed badly','b',1,'new')"); err != nil {
		t.Fatal(err)
	}
	item := LearnFoundCase{
		ID:       0,
		Title:    "t",
		Struggle: "s",
		Cause:    "c",
		Solution: "",
		Lesson:   "Always check the build first.",
		Triggers: []string{},
		Scope:    "everywhere",
		Always:   false,
		Risky:    false,
		Evidence: []LearnQuote{LearnQuote{Turn: 1, Kind: "struggle", Quote: "the build failed badly"}},
	}
	if err := learnStoreCase(h, db, item); err != nil {
		t.Fatal(err)
	}
	v, err := learnCount(db, "SELECT count(*) FROM cases", []Param{})
	if err != nil {
		t.Fatal(err)
	}
	if v != 0 {
		t.Fatal("assert failed: v != 0")
	}
	if learnLineOf("a --> b\nc") != "a b c" {
		t.Fatal("assert failed: learnLineOf(\"a --> b\\nc\") != \"a b c\"")
	}
}
