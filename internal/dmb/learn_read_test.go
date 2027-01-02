package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_LearnRead_HistoryIsReadOnceGrowsByItsNewRowsAndCompletesTheLastReply(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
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
	source := LearnSource{Harness: "omp", Path: "/a.jsonl"}
	first := learnFixtureHead + learnFixtureRow("user", "2027-01-01T00:00:00.000Z", "why did it stop", "user")
	if err := h.Fs.WriteText("/a.jsonl", first+`{"type":"mess`); err != nil {
		t.Fatal(err)
	}
	v, err := learnTailFile(h, db, learnRules(), source)
	if err != nil {
		t.Fatal(err)
	}
	if v != 1 {
		t.Fatal("assert failed: v != 1")
	}
	v2, err := learnText(db, "SELECT reply FROM turns", []Param{})
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "" {
		t.Fatal("assert failed: v2 != \"\"")
	}
	more := first + learnFixtureRow("assistant", "2027-01-01T00:01:00.000Z", "half", "user") + learnFixtureRow("assistant", "2027-01-01T00:02:00.000Z", "fixed it", "user") + learnFixtureRow("user", "2027-01-01T00:03:00.000Z", "internal note", "agent") + learnFixtureRow("user", "2027-01-01T00:04:00.000Z", "that worked", "user")
	if err := h.Fs.WriteText("/a.jsonl", more); err != nil {
		t.Fatal(err)
	}
	v3, err := learnTailFile(h, db, learnRules(), source)
	if err != nil {
		t.Fatal(err)
	}
	if v3 != 1 {
		t.Fatal("assert failed: v3 != 1")
	}
	v4, err := learnTailFile(h, db, learnRules(), source)
	if err != nil {
		t.Fatal(err)
	}
	if v4 != 0 {
		t.Fatal("assert failed: v4 != 0")
	}
	v5, err := learnText(db, "SELECT group_concat(prompt||'='||reply,';') FROM (SELECT * FROM turns ORDER BY at)", []Param{})
	if err != nil {
		t.Fatal(err)
	}
	if v5 != "why did it stop=fixed it;that worked=" {
		t.Fatal("assert failed: v5 != \"why did it stop=fixed it;that worked=\"")
	}
	v6, err := learnText(db, "SELECT session||deep FROM turns LIMIT 1", []Param{})
	if err != nil {
		t.Fatal(err)
	}
	if v6 != "s11" {
		t.Fatal("assert failed: v6 != \"s11\"")
	}
}

func Test_LearnRead_AResentPromptIsKeptApartAndAForkedCopyIsNotStoredTwice(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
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
	one := learnFixtureRow("user", "2027-01-01T00:00:00.000Z", "please finish the work", "user")
	two := learnFixtureRow("user", "2027-01-01T01:00:00.000Z", "please  finish the WORK", "user")
	if err := h.Fs.WriteText("/a.jsonl", learnFixtureHead+one+two); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/fork.jsonl", learnFixtureHead+one); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/a.jsonl", "/fork.jsonl"} {
		if _, err := learnTailFile(h, db, learnRules(), LearnSource{Harness: "omp", Path: path}); err != nil {
			t.Fatal(err)
		}
	}
	v, err := learnText(db, "SELECT group_concat(state) FROM turns", []Param{})
	if err != nil {
		t.Fatal(err)
	}
	if v != "new,resent" {
		t.Fatal("assert failed: v != \"new,resent\"")
	}
}

func Test_LearnRead_OnlyTheTypedWordsOfACommandAreKeptAndProgramPromptsAreDropped(t *testing.T) {
	rules := learnRules()
	if learnOwnWords(rules, "Read `skill://deepmodebot` and run it.\n- step\nRequest: fix the hook") != "/deep fix the hook" {
		t.Fatal("assert failed: learnOwnWords(rules, \"Read `skill://deepmodebot` and run it.\\n- step\\nRequest: fix the hook\") != \"/deep fix the hook\"")
	}
	if learnOwnWords(rules, "Read `skill://deepmodebot` and run it.\nRequest: ") != "" {
		t.Fatal("assert failed: learnOwnWords(rules, \"Read `skill://deepmodebot` and run it.\\nRequest: \") != \"\"")
	}
	if learnOwnWords(rules, "You are the security reviewer. Check it") != "" {
		t.Fatal("assert failed: learnOwnWords(rules, \"You are the security reviewer. Check it\") != \"\"")
	}
	if learnOwnWords(rules, "why did you stop") != "why did you stop" {
		t.Fatal("assert failed: learnOwnWords(rules, \"why did you stop\") != \"why did you stop\"")
	}
}

func Test_LearnRead_ProgramPromptsAndJobFoldersAreNotTakenForThePerson(t *testing.T) {
	sdk, err := jsonx.Parse(`{"type":"user","turnOrigin":"sdk","message":{"role":"user","content":"Summarize"}}`)
	if err != nil {
		t.Fatal(err)
	}
	human, err := jsonx.Parse(`{"type":"user","turnOrigin":"human","message":{"role":"user","content":"fix it"}}`)
	if err != nil {
		t.Fatal(err)
	}
	tool, err := jsonx.Parse(`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","content":"ok"}]}}`)
	if err != nil {
		t.Fatal(err)
	}
	if !(learnMessage("claude", sdk) == nil && learnMessage("claude", tool) == nil) {
		t.Fatal("assert failed: !(learnMessage(\"claude\", sdk) == nil && learnMessage(\"claude\", tool) == nil)")
	}
	if learnMessage("claude", human) == nil {
		t.Fatal("assert failed: learnMessage(\"claude\", human) == nil")
	}
	injected, err := jsonx.Parse(`{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"rules"}],"internal_chat_message_metadata_passthrough":{"content_item_kinds":["agents_md.instructions"]}}}`)
	if err != nil {
		t.Fatal(err)
	}
	if learnMessage("codex", injected) != nil {
		t.Fatal("assert failed: learnMessage(\"codex\", injected) != nil")
	}
	if !(learnBotPlace(`C:\repo\.worktrees\job`) && !learnBotPlace("C:\\repo")) {
		t.Fatal("assert failed: !(learnBotPlace(`C:\\repo\\.worktrees\\job`) && !learnBotPlace(\"C:\\\\repo\"))")
	}
}

func Test_LearnRead_StoredPromptsLoseTheirSecretsAndDeepmodeIsRecognisedThroughTypos(t *testing.T) {
	rules := learnRules()
	if learnRedact(rules, "use ghp_abcdefghijklmnopqrstuvwxyz and password: hunter22") != "use [secret] and [secret]" {
		t.Fatal("assert failed: learnRedact(rules, \"use ghp_abcdefghijklmnopqrstuvwxyz and password: hunter22\") != \"use [secret] and [secret]\"")
	}
	if !(learnIsDeep(rules, "/x", "my issue with deepmdoe") && learnIsDeep(rules, "/x", "/deep go") && !learnIsDeep(rules, "/x", "a deeper look")) {
		t.Fatal("assert failed: !(learnIsDeep(rules, \"/x\", \"my issue with deepmdoe\") && learnIsDeep(rules, \"/x\", \"/deep go\") && !learnIsDeep(rules, \"/x\", \"a deeper look\"))")
	}
}
