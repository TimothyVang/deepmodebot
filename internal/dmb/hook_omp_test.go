package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_HookOmp_OmpEditExtractionPreservesSessionTargetCountAndLineThresholds(t *testing.T) {
	input, err := jsonx.Parse(`{"path":"[src/a.ts#1234]","paths":["src/a.ts","artifact://output"],"input":"[src/a.ts#1234]\n+one\n-two\n+three"}`)
	if err != nil {
		t.Fatal(err)
	}
	files, count := hookOmpTargets("edit", input)
	if !(rt.Equal(files, []string{"src/a.ts"}) && count == 2) {
		t.Fatal("assert failed: !(rt.Equal(files, []string{\"src/a.ts\"}) && count == 2)")
	}
	_, n := hookOmpWritten("edit", input)
	if n != 2 {
		t.Fatal("assert failed: n != 2")
	}
	v, err := jsonx.Parse(`{"content":"a\nb\n"}`)
	if err != nil {
		t.Fatal(err)
	}
	_, lines := hookOmpWritten("write", v)
	if lines != 3 {
		t.Fatal("assert failed: lines != 3")
	}
}

func Test_HookOmp_OmpInlineOverridesCannotReplaceInspectionOrPushAuthorization(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	h.Env.Set("OMP_GUARD_DATA_DIR", "/fixture")
	hookOmpSave(h, "trial", HookOmpState{InspectionTurn: true, SpecInjected: true, Thrash: HookThrashState{}, Gates: HookTargetGates{}})
	raw := `{"specInjected":false,"hasEditedRepo":true,"inspectionTurn":false,"requestedPush":{"root":"/a","origin":"id","branch":"main","prompt_hash":"hash"}}`
	v, err := jsonx.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	state := hookOmpRead(h, "trial", v)
	if !(!state.SpecInjected && state.HasEditedRepo && state.InspectionTurn && state.RequestedPush == nil) {
		t.Fatal("assert failed: !(!state.SpecInjected && state.HasEditedRepo && state.InspectionTurn && state.RequestedPush == nil)")
	}
}

func Test_HookOmp_OmpTaskBudgetTakesPrecedenceOverSizeAndOverheadModelRouting(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	payload, err := jsonx.Parse(`{"ctx":{"sessionId":"test","cwd":"/repo","taskSize":"XS"},"event":{"agent":"scout","quota_budget":{"max_subagents_per_task":1},"patterns":["other"]}}`)
	if err != nil {
		t.Fatal(err)
	}
	e := hookOmpEvent(h, payload)
	if hookOmpInlineBudget(e, true) {
		t.Fatal("assert failed: hookOmpInlineBudget(e, true)")
	}
	if !rt.Equal(visualStrings(hookOmpSpawn(h, e, HookOmpState{Thrash: HookThrashState{}, Gates: HookTargetGates{}}), "model"), []string{"@smol", "other"}) {
		t.Fatal("assert failed: !rt.Equal(visualStrings(hookOmpSpawn(h, e, HookOmpState{Thrash: HookThrashState{}, Gates: HookTargetGates{}}), \"model\"), []string{\"@smol\", \"other\"})")
	}
	e.Sub = true
	if boardDisplay(hookOmpSpawn(h, e, HookOmpState{Thrash: HookThrashState{}, Gates: HookTargetGates{}}), "reason", "") != hookOmpNestedReason {
		t.Fatal("assert failed: boardDisplay(hookOmpSpawn(h, e, HookOmpState{Thrash: HookThrashState{}, Gates: HookTargetGates{}}), \"reason\", \"\") != hookOmpNestedReason")
	}
	e.Sub = false
	e.Ev = jsonx.Value{}
	if !mcpBool(hookOmpSpawn(h, e, HookOmpState{Thrash: HookThrashState{}, Gates: HookTargetGates{}}), "block") {
		t.Fatal("assert failed: !mcpBool(hookOmpSpawn(h, e, HookOmpState{Thrash: HookThrashState{}, Gates: HookTargetGates{}}), \"block\")")
	}
}

func Test_HookOmp_OmpInspectionStateCannotOverrideAnArmedEditTurn(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	h.Process = sys.TestProcess()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	v, err := jsonx.Parse(`{"sessionId":"demo","cwd":"/repo","prompt":"explain the files"}`)
	if err != nil {
		t.Fatal(err)
	}
	e := hookOmpEvent(h, v)
	state := HookOmpState{Thrash: HookThrashState{}, Gates: HookTargetGates{}}
	hookOmpBegin(h, &state, e, "/repo")
	if !(state.InspectionTurn && state.InlineOnly) {
		t.Fatal("assert failed: !(state.InspectionTurn && state.InlineOnly)")
	}
	state.SpecTurnArmed = true
	state.InspectionTurn = false
	hookOmpBegin(h, &state, e, "/repo")
	if state.InspectionTurn {
		t.Fatal("assert failed: state.InspectionTurn")
	}
}

func Test_HookOmp_OmpEventRoutingRejectsMalformedEditsAndPreservesTaskInput(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	h.Random = sys.FixedRandom()
	h.Clock = sys.FixedClock()
	h.Process = sys.TestProcess()
	h.Stdio = sys.CaptureStdio()
	h.Tasks = rt.Tasks(1)
	h.Env.Set("OMP_GUARD_DATA_DIR", "/fixture")
	if err := h.Fs.MakeDirAll("/repo/.git"); err != nil {
		t.Fatal(err)
	}
	edit, err := jsonx.Parse(`{"ctx":{"cwd":"/repo"},"event":{"toolName":"edit","input":{"input":"+line"}}}`)
	if err != nil {
		t.Fatal(err)
	}
	response := hookHandleOmpEvent(h, "tool_call", edit)
	if !(mcpBool(response, "block") && strings.Contains(boardDisplay(response, "reason", ""), "no parseable")) {
		t.Fatal("assert failed: !(mcpBool(response, \"block\") && strings.Contains(boardDisplay(response, \"reason\", \"\"), \"no parseable\"))")
	}
	task, err := jsonx.Parse(`{"ctx":{"cwd":"/repo"},"event":{"tool_name":"task","input":{"context":"Review","agent":"scout"}}}`)
	if err != nil {
		t.Fatal(err)
	}
	input, _ := hookHandleOmpEvent(h, "tool-call", task).Get("input")
	if boardDisplay(input, "agent", "") != "scout" {
		t.Fatal("assert failed: boardDisplay(input, \"agent\", \"\") != \"scout\"")
	}
	context := boardDisplay(input, "context", "")
	if !(strings.Contains(context, "skill://deepmodebot/worker.md") && strings.HasSuffix(context, "\nReview")) {
		t.Fatal("assert failed: !(strings.Contains(context, \"skill://deepmodebot/worker.md\") && strings.HasSuffix(context, \"\\nReview\"))")
	}
	if hookHandleOmpEvent(h, "unknown", task).Encode() != "{}" {
		t.Fatal("assert failed: hookHandleOmpEvent(h, \"unknown\", task).Encode() != \"{}\"")
	}
	v, err := hookOmpCLI(h, []string{"tool-call"}, "{")
	if err != nil {
		t.Fatal(err)
	}
	if v != 0 {
		t.Fatal("assert failed: v != 0")
	}
}
