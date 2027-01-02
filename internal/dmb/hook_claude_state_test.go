package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_HookClaudeState_ClaudeLegacySessionFilesRetainActiveDefaultsWhilePreservingIndividualValidFields(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Clock = sys.FixedClock()
	path := wsDisplay(claudeMarkPath("/.scratch/fixture", hookSanitizeID("ab/c")))
	if path != "/.scratch/fixture/active-sessions/abc" {
		t.Fatal("assert failed: path != \"/.scratch/fixture/active-sessions/abc\"")
	}
	if claudeReadMark(h, path) != nil {
		t.Fatal("assert failed: claudeReadMark(h, path) != nil")
	}
	state := HookSessionMark{SpecEnforced: true, EditedRepo: true, Thrash: HookThrashState{}, Gates: HookTargetGates{}}
	state.Gates.Roots = append(state.Gates.Roots, "repo")
	hookWriteMark(h, path, state, false)
	found := claudeReadMark(h, path)
	if found == nil {
		found = new(HookSessionMark{Thrash: HookThrashState{}, Gates: HookTargetGates{}})
	}
	saved := *found
	if !(!saved.Active && saved.EditedRepo && saved.SpecEnforced && len(saved.Gates.Roots) == 1) {
		t.Fatal("assert failed: !(!saved.Active && saved.EditedRepo && saved.SpecEnforced && len(saved.Gates.Roots) == 1)")
	}
	if err := h.Fs.WriteText(path, `{"active":false,"edited_repo":true,"thrash":false}`); err != nil {
		t.Fatal(err)
	}
	found2 := claudeReadMark(h, path)
	if found2 == nil {
		found2 = new(HookSessionMark{Thrash: HookThrashState{}, Gates: HookTargetGates{}})
	}
	partial := *found2
	if !(!partial.Active && partial.EditedRepo) {
		t.Fatal("assert failed: !(!partial.Active && partial.EditedRepo)")
	}
	for _, raw := range []string{"", "invalid", `{"active":null,"thrash":false}`} {
		if err := h.Fs.WriteText(path, raw); err != nil {
			t.Fatal(err)
		}
		found3 := claudeReadMark(h, path)
		if found3 == nil {
			found3 = new(HookSessionMark{Thrash: HookThrashState{}, Gates: HookTargetGates{}})
		}
		if !found3.Active {
			t.Fatal("assert failed: !found3.Active")
		}
	}
}

func Test_HookClaudeState_ClaudeSlashCommandAndContextResponsesPreserveHookWireFormat(t *testing.T) {
	v, v2 := claudeActivation(" /deepmodebot:review-pr 1")
	if (rt.Tuple2[bool, bool]{A: v, B: v2}) != (rt.Tuple2[bool, bool]{A: true, B: true}) {
		t.Fatal("assert failed: (rt.Tuple2[bool, bool]{A: v, B: v2}) != (rt.Tuple2[bool, bool]{A: true, B: true})")
	}
	v3, v4 := claudeActivation("/deep prompt")
	if (rt.Tuple2[bool, bool]{A: v3, B: v4}) != (rt.Tuple2[bool, bool]{A: true, B: false}) {
		t.Fatal("assert failed: (rt.Tuple2[bool, bool]{A: v3, B: v4}) != (rt.Tuple2[bool, bool]{A: true, B: false})")
	}
	v5, v6 := claudeActivation("/deeper")
	if (rt.Tuple2[bool, bool]{A: v5, B: v6}) != (rt.Tuple2[bool, bool]{A: false, B: false}) {
		t.Fatal("assert failed: (rt.Tuple2[bool, bool]{A: v5, B: v6}) != (rt.Tuple2[bool, bool]{A: false, B: false})")
	}
	v7, v8 := claudeActivation("/PR-THREAD")
	if (rt.Tuple2[bool, bool]{A: v7, B: v8}) != (rt.Tuple2[bool, bool]{A: false, B: true}) {
		t.Fatal("assert failed: (rt.Tuple2[bool, bool]{A: v7, B: v8}) != (rt.Tuple2[bool, bool]{A: false, B: true})")
	}
	output := rt.Or(claudeDeny("quoted \"text\""), "")
	if !strings.Contains(output, `"permissionDecision": "deny"`) {
		t.Fatal("assert failed: !strings.Contains(output, `\"permissionDecision\": \"deny\"`)")
	}
	obj, err := jsonx.Parse(output)
	if err != nil {
		t.Fatal(err)
	}
	v9, ok := obj.Get("hookSpecificOutput")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if boardDisplay(v9, "permissionDecisionReason", "") != "quoted \"text\"" {
		t.Fatal("assert failed: boardDisplay(v9, \"permissionDecisionReason\", \"\") != \"quoted \\\"text\\\"\"")
	}
	if claudeStopOutput("stop") != `{"decision":"block","reason":"stop"}` {
		t.Fatal("assert failed: claudeStopOutput(\"stop\") != `{\"decision\":\"block\",\"reason\":\"stop\"}`")
	}
}
