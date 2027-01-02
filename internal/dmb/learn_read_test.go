package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func TestAntigravityTranscriptAdmission(t *testing.T) {
	h := &Host{Host: sys.Host{Fs: sys.NewMemFs(), Clock: sys.FixedClock()}}
	db, err := openDB(":memory:", false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { SqliteClose(db) })
	if err := execute(db, learnSchema); err != nil {
		t.Fatal(err)
	}
	row := func(kind, at, content string) string {
		return `{"type":` + jsonx.Encode(kind) + `,"source":"USER_EXPLICIT","created_at":"2026-12-05T` + at + `:00Z","content":` + jsonx.Encode(content) + "}\n"
	}
	prompt := func(at, text string) string {
		return row("USER_INPUT", at, "<USER_REQUEST>\n"+text+"\n</USER_REQUEST>\n<ADDITIONAL_METADATA>\nlocal time")
	}
	scan := func(src LearnSource, text string, want int) {
		t.Helper()
		if err := h.Fs.WriteText(src.Path, text); err != nil {
			t.Fatal(err)
		}
		got, err := learnTailFile(h, db, learnRules(), src)
		if err != nil || got != want {
			t.Fatalf("%s: added %d, want %d: %v", src.Path, got, want, err)
		}
	}
	source := LearnSource{Harness: "antigravity", Path: "/known.jsonl", Session: "a1", Cwd: learnAgyFolder(`["file:///c%3A/my%20work/deepmodebot"]`)}
	first := prompt("01:00", "fix the hook") + row("PLANNER_RESPONSE", "01:01", "fixed it") +
		`{"type":"PLANNER_RESPONSE","created_at":"2026-12-05T01:02:00Z","tool_calls":[{"name":"edit"}]}` + "\n"
	scan(source, first, 1)
	scan(source, first+prompt("01:03", "still broken"), 1)
	got, err := learnText(db, "SELECT group_concat(prompt||'='||reply,';') FROM (SELECT * FROM turns WHERE session='a1' ORDER BY at)", nil)
	if err != nil || got != "fix the hook=fixed it;still broken=" {
		t.Fatalf("stored transcript: %q, %v", got, err)
	}
	got, err = learnText(db, "SELECT session||'|'||cwd||'|'||deep FROM turns WHERE session='a1' ORDER BY at LIMIT 1", nil)
	if err != nil || got != "a1|c:/my work/deepmodebot|1" {
		t.Fatalf("stored identity: %q, %v", got, err)
	}

	unconfirmed := LearnSource{Harness: "antigravity", Path: "/unconfirmed.jsonl", Session: "a2", Unconfirmed: true}
	one := prompt("02:00", "audit this picture")
	scan(unconfirmed, one, 0)
	scan(unconfirmed, one+prompt("02:05", "now fix it"), 2)

	pending := LearnSource{Harness: "antigravity", Path: "/pending.jsonl", Session: "a3", Unconfirmed: true}
	one = prompt("03:00", "review this drawing")
	scan(pending, one, 0)
	pending.Unconfirmed = false
	scan(pending, one, 1)

	job := LearnSource{Harness: "antigravity", Path: "/job.jsonl", Session: "a4", Cwd: "c:/repo/.worktrees/job"}
	scan(job, prompt("04:00", "exclude this job"), 0)
	got, err = learnText(db, "SELECT group_concat(session||':'||prompt,';') FROM (SELECT * FROM turns WHERE session<>'a1' ORDER BY at)", nil)
	if err != nil || got != "a2:audit this picture;a2:now fix it;a3:review this drawing" {
		t.Fatalf("admitted turns: %q, %v", got, err)
	}
}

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
