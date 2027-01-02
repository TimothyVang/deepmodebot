package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_HookCodexTest_CodexHooksCollectEveryPatchTargetAndIgnoreExamplesInTheBody(t *testing.T) {
	input, err := jsonx.Parse(`{"command":["apply_patch","*** Begin Patch\n*** Add File: a.rs\n+*** Add File: body.rs\n *** Update File: b.rs\n\t*** Move to: c.rs\n  *** Delete File: d.rs\n context *** Add File: e.rs\n*** End Patch"],"file_path":"b.rs"}`)
	if err != nil {
		t.Fatal(err)
	}
	edit := codexParseWrite(input)
	if !rt.Equal(edit.Targets, []string{"a.rs", "b.rs", "c.rs", "d.rs"}) {
		t.Fatal("assert failed: !rt.Equal(edit.Targets, []string{\"a.rs\", \"b.rs\", \"c.rs\", \"d.rs\"})")
	}
	if edit.Lines != 1 {
		t.Fatal("assert failed: edit.Lines != 1")
	}
	v, err := jsonx.Parse(`{"file_path":" a ","new_string":"1\n2\n"}`)
	if err != nil {
		t.Fatal(err)
	}
	plain := codexParseWrite(v)
	if !(rt.Equal(plain.Targets, []string{"a"}) && plain.Lines == 2) {
		t.Fatal("assert failed: !(rt.Equal(plain.Targets, []string{\"a\"}) && plain.Lines == 2)")
	}
}

func Test_HookCodexTest_CodexCLIRoutesIncomingEventsAndRejectsDataDirWithoutAValue(t *testing.T) {
	v, v2 := codexArgs([]string{})
	if (rt.Tuple2[string, string]{A: v, B: v2}) != (rt.Tuple2[string, string]{A: "auto", B: ""}) {
		t.Fatal("assert failed: (rt.Tuple2[string, string]{A: v, B: v2}) != (rt.Tuple2[string, string]{A: \"auto\", B: \"\"})")
	}
	v3, v4 := codexArgs([]string{"--data-dir"})
	if (rt.Tuple2[string, string]{A: v3, B: v4}) != (rt.Tuple2[string, string]{A: "", B: ""}) {
		t.Fatal("assert failed: (rt.Tuple2[string, string]{A: v3, B: v4}) != (rt.Tuple2[string, string]{A: \"\", B: \"\"})")
	}
	v5, v6 := codexArgs([]string{"stop", "--data-dir"})
	if (rt.Tuple2[string, string]{A: v5, B: v6}) != (rt.Tuple2[string, string]{A: "", B: ""}) {
		t.Fatal("assert failed: (rt.Tuple2[string, string]{A: v5, B: v6}) != (rt.Tuple2[string, string]{A: \"\", B: \"\"})")
	}
	v7, v8 := codexArgs([]string{"--data-dir", "d"})
	if (rt.Tuple2[string, string]{A: v7, B: v8}) != (rt.Tuple2[string, string]{A: "auto", B: "d"}) {
		t.Fatal("assert failed: (rt.Tuple2[string, string]{A: v7, B: v8}) != (rt.Tuple2[string, string]{A: \"auto\", B: \"d\"})")
	}
	v9, v10 := codexArgs([]string{"stop", "--data-dir", "d"})
	if (rt.Tuple2[string, string]{A: v9, B: v10}) != (rt.Tuple2[string, string]{A: "stop", B: "d"}) {
		t.Fatal("assert failed: (rt.Tuple2[string, string]{A: v9, B: v10}) != (rt.Tuple2[string, string]{A: \"stop\", B: \"d\"})")
	}
	v11, v12 := codexArgs([]string{"activate", "d"})
	if (rt.Tuple2[string, string]{A: v11, B: v12}) != (rt.Tuple2[string, string]{A: "activate", B: "d"}) {
		t.Fatal("assert failed: (rt.Tuple2[string, string]{A: v11, B: v12}) != (rt.Tuple2[string, string]{A: \"activate\", B: \"d\"})")
	}
	v13, err := jsonx.Parse(`{"hook_event_name":"SubagentStop"}`)
	if err != nil {
		t.Fatal(err)
	}
	if codexAutoMode(v13) != "" {
		t.Fatal("assert failed: codexAutoMode(v13) != \"\"")
	}
	v14, err := jsonx.Parse(`{"hookEventName":"Stop"}`)
	if err != nil {
		t.Fatal(err)
	}
	if codexAutoMode(v14) != "stop" {
		t.Fatal("assert failed: codexAutoMode(v14) != \"stop\"")
	}
	if !codexActivated("please $deepmodebot fix it") {
		t.Fatal("assert failed: !codexActivated(\"please $deepmodebot fix it\")")
	}
	if !codexActivated("$deepmodebot:deepmodebot ship") {
		t.Fatal("assert failed: !codexActivated(\"$deepmodebot:deepmodebot ship\")")
	}
	if codexActivated("cost is $deepmodebotx") {
		t.Fatal("assert failed: codexActivated(\"cost is $deepmodebotx\")")
	}
	if !codexReadOnly("$deepmodebot:review-pr 12") {
		t.Fatal("assert failed: !codexReadOnly(\"$deepmodebot:review-pr 12\")")
	}
	deny := codexDeny("reason")
	out, _ := deny.Get("hookSpecificOutput")
	if boardDisplay(out, "permissionDecision", "") != "deny" {
		t.Fatal("assert failed: boardDisplay(out, \"permissionDecision\", \"\") != \"deny\"")
	}
	if boardDisplay(out, "permissionDecisionReason", "") != "reason" {
		t.Fatal("assert failed: boardDisplay(out, \"permissionDecisionReason\", \"\") != \"reason\"")
	}
	if codexContext("PreToolUse", []string{}).Encode() != "{}" {
		t.Fatal("assert failed: codexContext(\"PreToolUse\", []string{}).Encode() != \"{}\"")
	}
}

func Test_HookCodexTest_CodexHooksRetainLegacyActiveMarkersAndPersistThrashContextInMemory(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Clock = sys.FixedClock()
	if err := h.Fs.MakeDirAll("/guard/active-sessions"); err != nil {
		t.Fatal(err)
	}
	mark := "/guard/active-sessions/example"
	if codexReadMark(h, mark) != nil {
		t.Fatal("assert failed: codexReadMark(h, mark) != nil")
	}
	if err := h.Fs.WriteText(mark, ""); err != nil {
		t.Fatal(err)
	}
	found := codexReadMark(h, mark)
	if found == nil {
		found = new(HookSessionMark{Thrash: HookThrashState{}, Gates: HookTargetGates{}})
	}
	if !found.Active {
		t.Fatal("assert failed: !found.Active")
	}
	state := HookSessionMark{SpecEnforced: true, ResumeInjected: true, Thrash: HookThrashState{}, Gates: HookTargetGates{}}
	hookWriteMark(h, mark, state, false)
	found2 := codexReadMark(h, mark)
	if found2 == nil {
		found2 = new(HookSessionMark{Thrash: HookThrashState{}, Gates: HookTargetGates{}})
	}
	saved := *found2
	if !(!saved.Active && saved.SpecEnforced && saved.ResumeInjected) {
		t.Fatal("assert failed: !(!saved.Active && saved.SpecEnforced && saved.ResumeInjected)")
	}
	session := HookCodexSession{Cwd: "/project", Roots: []string{"/project"}, Sid: "example", Mark: mark}
	call := CodexCall{Session: session, State: saved, Active: false, Enforced: true, Worker: false}
	codexRecord(h, call, true, HookThrashSignalEdit{"/project/a"})
	found3 := codexReadMark(h, mark)
	if found3 == nil {
		found3 = new(HookSessionMark{Thrash: HookThrashState{}, Gates: HookTargetGates{}})
	}
	next := *found3
	if !(next.EditedRepo && next.Thrash.SameFileEditStreak == 1) {
		t.Fatal("assert failed: !(next.EditedRepo && next.Thrash.SameFileEditStreak == 1)")
	}
}

func Test_HookCodexTest_CodexChecksProjectWritePoliciesBeforeActivationAndFencesOutsidePathsWhenActive(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	if err := h.Fs.MakeDirAll("/project/.deepmodebot"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/project/.deepmodebot/policy.xml", "<runtime no-python=\"true\"/>"); err != nil {
		t.Fatal(err)
	}
	session := HookCodexSession{Cwd: "/project", Roots: []string{"/project"}, Sid: "example", Mark: ""}
	call := CodexCall{
		Session:  session,
		State:    HookSessionMark{Thrash: HookThrashState{}, Gates: HookTargetGates{}},
		Active:   false,
		Enforced: false,
		Worker:   false,
	}
	if codexWriteReason(h, call, "file.py", CodexWrite{}) == nil {
		t.Fatal("assert failed: codexWriteReason(h, call, \"file.py\", CodexWrite{}) == nil")
	}
	call.Active = true
	if codexWriteReason(h, call, "../elsewhere/file.rs", CodexWrite{}) == nil {
		t.Fatal("assert failed: codexWriteReason(h, call, \"../elsewhere/file.rs\", CodexWrite{}) == nil")
	}
	if codexWriteReason(h, call, "file.rs", CodexWrite{}) != nil {
		t.Fatal("assert failed: codexWriteReason(h, call, \"file.rs\", CodexWrite{}) != nil")
	}
}
