package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_LearnCLI_TurningLearningOffStopsTheBackgroundWorkerButNotATypedRun(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	h.Clock = sys.FixedClock()
	h.Env.Set("DEEPMODEBOT_HOME", "/h")
	db, err := openDB(":memory:", false)
	if err != nil {
		t.Fatal(err)
	}
	defer SqliteClose(db)
	if err := execute(db, learnSchema); err != nil {
		t.Fatal(err)
	}
	on := LearnConfig{On: true}
	if err := learnWrite(h, "config.json", jsonx.Encode(on)); err != nil {
		t.Fatal(err)
	}
	if allowed, err := learnMayWork(h, db, on, false); err != nil || !allowed {
		t.Fatalf("background admission while enabled: %v, %v", allowed, err)
	}
	off := LearnConfig{}
	if err := learnWrite(h, "config.json", jsonx.Encode(off)); err != nil {
		t.Fatal(err)
	}
	if allowed, err := learnMayWork(h, db, on, false); err != nil || allowed {
		t.Fatalf("already-running background admission after off: %v, %v", allowed, err)
	}
	if allowed, err := learnMayWork(h, db, off, true); err != nil || !allowed {
		t.Fatalf("explicit admission while disabled: %v, %v", allowed, err)
	}
	if allowed, err := learnMayWork(h, db, LearnConfig{DailyCalls: new(uint64(0))}, true); err != nil || allowed {
		t.Fatalf("explicit admission with zero cap: %v, %v", allowed, err)
	}
}

func Test_LearnCLI_APromptThatCallsALessonWrongTurnsOffTheOneShownLast(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	h.Clock = sys.FixedClock()
	h.Env.Set("HOME", "/home")
	h.Env.Set("DEEPMODEBOT_HOME", "/h")
	if err := h.Fs.MakeDirAll(learnFile(h, "inbox")); err != nil {
		t.Fatal(err)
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
	if err := execute(db, "INSERT INTO cases VALUES(1,'t','s','c','open','','x'); INSERT INTO lessons(id,case_id,text,triggers,scope,state,created,live_at) VALUES(1,1,'One.','[]','everywhere','hint','x','x'),(2,1,'Two.','[]','everywhere','hint','x','x'); INSERT INTO shown VALUES(2,'s','2026-01-01'),(1,'s','2026-01-02')"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(learnFile(h, "inbox/s-1.json"), jsonx.Encode(LearnNote{Session: "s", At: "2026-01-03", Shown: []int64{}, Wrong: true})); err != nil {
		t.Fatal(err)
	}
	v, err := learnTakeNotes(h, db)
	if err != nil {
		t.Fatal(err)
	}
	if v != 1 {
		t.Fatal("assert failed: v != 1")
	}
	v2, err := learnText(db, "SELECT group_concat(state) FROM (SELECT state FROM lessons ORDER BY id)", []Param{})
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "off,hint" {
		t.Fatal("assert failed: v2 != \"off,hint\"")
	}
	if len(learnFolder(h, learnFile(h, "inbox"))) != 0 {
		t.Fatal("assert failed: len(learnFolder(h, learnFile(h, \"inbox\"))) != 0")
	}
	v3, err := learnCase(db, 1)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(v3, "the user said it is wrong") {
		t.Fatal("assert failed: !strings.Contains(v3, \"the user said it is wrong\")")
	}
	v4, err := learnStatus(h, db, LearnConfig{DailyCalls: new(uint64(60)), Finder: "anthropic/claude-opus-5-6", Challenger: "openai-codex/gpt-6.2-sol"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(v4, "Learning is off") {
		t.Fatal("assert failed: !strings.Contains(v4, \"Learning is off\")")
	}
	if err := execute(db, "UPDATE lessons SET reason='"+learnRetired+": in 1 of 2 chats before' WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	v5, err := learnStatus(h, db, LearnConfig{DailyCalls: new(uint64(60)), Finder: "anthropic/claude-opus-5-6", Challenger: "openai-codex/gpt-6.2-sol"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(v5, "brings one back for good):\n1. One.\n   did not help: in 1 of 2 chats before\n") {
		t.Fatal("assert failed: !strings.Contains(v5, \"brings one back for good):\\n1. One.\\n   did not help: in 1 of 2 chats before\\n\")")
	}
}
