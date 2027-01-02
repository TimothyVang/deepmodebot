package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_HookClaude_ClaudeMultiEditAndNotebookSamplesCountInsertedLinesAndPreserveMotionMarkers(t *testing.T) {
	multi, err := jsonx.Parse(`{"edits":[{"new_string":"from 'remotion'\nline2"},{"new_string":"3\n4\n5"},{"old_string":"x"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	lines, sample := claudeSample("MultiEdit", multi)
	if !(lines == 5 && sample == `from 'remotion'
line2
3
4
5`) {
		t.Fatal("assert failed: !(lines == 5 && sample == `from 'remotion'\nline2\n3\n4\n5`)")
	}
	nb, err := jsonx.Parse(`{"new_source":"line1\nline2\nline3"}`)
	if err != nil {
		t.Fatal(err)
	}
	v, v2 := claudeSample("NotebookEdit", nb)
	if (rt.Tuple2[int, string]{A: v, B: v2}) != (rt.Tuple2[int, string]{A: 3, B: "line1\nline2\nline3"}) {
		t.Fatal("assert failed: (rt.Tuple2[int, string]{A: v, B: v2}) != (rt.Tuple2[int, string]{A: 3, B: \"line1\\nline2\\nline3\"})")
	}
	v3, v4 := claudeSample("Edit", multi)
	if (rt.Tuple2[int, string]{A: v3, B: v4}) != (rt.Tuple2[int, string]{A: 0, B: ""}) {
		t.Fatal("assert failed: (rt.Tuple2[int, string]{A: v3, B: v4}) != (rt.Tuple2[int, string]{A: 0, B: \"\"})")
	}
}

func Test_HookClaude_ClaudeToolSignalsUpdateOnlyActiveOrEnforcedSessionsAndEmitContextOnRepeatedEdits(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Clock = sys.FixedClock()
	run := ClaudeRun{
		Mark:     "/.scratch/active-sessions/fixture",
		Sid:      "fixture",
		Roots:    []string{"/project"},
		State:    HookSessionMark{Thrash: HookThrashState{}, Gates: HookTargetGates{}},
		Loaded:   false,
		Active:   false,
		Enforced: false,
		Worker:   false,
	}
	if claudeFinish(h, &run, true, HookThrashSignalEdit{"/project/file"}) != nil {
		t.Fatal("assert failed: claudeFinish(h, &run, true, HookThrashSignalEdit{\"/project/file\"}) != nil")
	}
	if claudeReadMark(h, run.Mark) != nil {
		t.Fatal("assert failed: claudeReadMark(h, run.Mark) != nil")
	}
	run.Enforced = true
	for range 4 {
		if claudeFinish(h, &run, true, HookThrashSignalEdit{"/project/file"}) != nil {
			t.Fatal("assert failed: claudeFinish(h, &run, true, HookThrashSignalEdit{\"/project/file\"}) != nil")
		}
	}
	output := rt.Or(claudeFinish(h, &run, true, HookThrashSignalEdit{"/project/file"}), "")
	obj, err := jsonx.Parse(output)
	if err != nil {
		t.Fatal(err)
	}
	context, ok := obj.Get("hookSpecificOutput")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if boardDisplay(context, "hookEventName", "") != "PreToolUse" {
		t.Fatal("assert failed: boardDisplay(context, \"hookEventName\", \"\") != \"PreToolUse\"")
	}
	if !strings.Contains(boardDisplay(context, "additionalContext", ""), "5 consecutive times") {
		t.Fatal("assert failed: !strings.Contains(boardDisplay(context, \"additionalContext\", \"\"), \"5 consecutive times\")")
	}
	found := claudeReadMark(h, run.Mark)
	if found == nil {
		found = new(HookSessionMark{Thrash: HookThrashState{}, Gates: HookTargetGates{}})
	}
	saved := *found
	if !(saved.EditedRepo && saved.Thrash.SameFileEditStreak == 5) {
		t.Fatal("assert failed: !(saved.EditedRepo && saved.Thrash.SameFileEditStreak == 5)")
	}
}
