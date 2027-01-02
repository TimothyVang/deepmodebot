package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_LoopManifest_LoopManifestScopesDistinguishAGreenSprintFromFullCompletionAndCountPendingInventory(t *testing.T) {
	data, err := jsonx.Parse(`{"product":"App","slices":[{"id":"a","title":"One"},{"id":" b ","title":"Two","sprint":2,"sme_gate":"required"}],"inventory":[{"id":" x ","status":"pending"},{"status":"included"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	scope := loopManifestScope(data, new(int64(1)))
	if !(len(scope.Blockers) == 0 && len(scope.Active) == 1) {
		t.Fatal("assert failed: !(len(scope.Blockers) == 0 && len(scope.Active) == 1)")
	}
	if !(len(scope.Pending) == 1 && scope.Pending[0] == "x") {
		t.Fatal("assert failed: !(len(scope.Pending) == 1 && scope.Pending[0] == \"x\")")
	}
	lines := loopManifestReport(scope, loopManifestHeader(scope, 1), []jsonx.Value{}, false)
	if !strings.Contains(lines, "[DEFERRED sprint 2] b: Two") {
		t.Fatal("assert failed: !strings.Contains(lines, \"[DEFERRED sprint 2] b: Two\")")
	}
	if !strings.Contains(lines, "Inventory: included=1, duplicate=0, non_target=0, blocked=0, pending=1") {
		t.Fatal("assert failed: !strings.Contains(lines, \"Inventory: included=1, duplicate=0, non_target=0, blocked=0, pending=1\")")
	}
	if !strings.Contains(lines, "[inventory gate failed] 1 unclassified pending inventory item(s): x") {
		t.Fatal("assert failed: !strings.Contains(lines, \"[inventory gate failed] 1 unclassified pending inventory item(s): x\")")
	}
	result := loopManifestSummary(scope, 1, []jsonx.Value{})
	if !(!mcpBool(result, "ready") && !mcpBool(result, "scope_complete")) {
		t.Fatal("assert failed: !(!mcpBool(result, \"ready\") && !mcpBool(result, \"scope_complete\"))")
	}
	summary := loopBuildScopeSummary("manifest.json", data, new(int64(1)), new(result), new("cli"))
	if !(boardRenderScore(summary, "passed_slices") == 1 && boardRenderScore(summary, "total_slices") == 2) {
		t.Fatal("assert failed: !(boardRenderScore(summary, \"passed_slices\") == 1 && boardRenderScore(summary, \"total_slices\") == 2)")
	}
	if boardDisplay(summary, "active_sprint_source", "") != "cli" {
		t.Fatal("assert failed: boardDisplay(summary, \"active_sprint_source\", \"\") != \"cli\"")
	}
}

func Test_LoopManifest_LoopCompletionRequiresEveryRequestedItemEvenWhenAllActiveChecksPass(t *testing.T) {
	raw := `{"slices":[{"id":"search"},{"id":"full","sprint":4}],"inventory":[{"id":"book","status":"blocked","evidence":"sample only","unblock":"provide full text"}]}`
	v, err := jsonx.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	blocked := loopManifestScope(v, nil)
	partial := loopManifestSummary(blocked, 2, []jsonx.Value{})
	if !(!mcpBool(partial, "ready") && !mcpBool(partial, "scope_complete")) {
		t.Fatal("assert failed: !(!mcpBool(partial, \"ready\") && !mcpBool(partial, \"scope_complete\"))")
	}
	if !rt.Equal(visualStrings(partial, "blocked_inventory"), []string{"book"}) {
		t.Fatal("assert failed: !rt.Equal(visualStrings(partial, \"blocked_inventory\"), []string{\"book\"})")
	}
	data, err := jsonx.Parse(rt.Replace(raw, `"status":"blocked"`, `"status":"included","slice":"full"`))
	if err != nil {
		t.Fatal(err)
	}
	sprint := loopManifestSummary(loopManifestScope(data, new(int64(1))), 1, []jsonx.Value{})
	if !(mcpBool(sprint, "ready") && !mcpBool(sprint, "scope_complete")) {
		t.Fatal("assert failed: !(mcpBool(sprint, \"ready\") && !mcpBool(sprint, \"scope_complete\"))")
	}
	v2, err := jsonx.Parse(`{"exit_code":6,"stage":"sprint_checkpoint","active_sprint":1}`)
	if err != nil {
		t.Fatal(err)
	}
	guidance := loopBuildStatusGuidance("goal.md", "trail", new(v2), sprint, false, false, new(int64(1)))
	if boardDisplay(guidance, "resume_command", "") != "dmb loop run goal.md --sprint 4" {
		t.Fatal("assert failed: boardDisplay(guidance, \"resume_command\", \"\") != \"dmb loop run goal.md --sprint 4\"")
	}
	all := loopManifestScope(data, nil)
	if mcpBool(loopManifestSummary(all, 1, []jsonx.Value{}), "scope_complete") {
		t.Fatal("assert failed: mcpBool(loopManifestSummary(all, 1, []jsonx.Value{}), \"scope_complete\")")
	}
	if !mcpBool(loopManifestSummary(all, 2, []jsonx.Value{}), "scope_complete") {
		t.Fatal("assert failed: !mcpBool(loopManifestSummary(all, 2, []jsonx.Value{}), \"scope_complete\")")
	}
}

func Test_LoopManifest_LoopManifestSMEAndDeferredOnlyChecksStopBeforeDispatch(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	h.Process = sys.TestProcess()
	h.Clock = sys.FixedClock()
	data, err := jsonx.Parse(`{"product":"App","slices":[{"id":"a","sprint":2,"sme_gate":"required"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	code, text, summary := loopEvaluateManifest(h, data, "/repo", []string{}, 1.0, nil)
	if !(rt.Equal(code, new(int32(1))) && strings.Contains(text, "blocked by: slice:a")) {
		t.Fatal("assert failed: !(rt.Equal(code, new(int32(1))) && strings.Contains(text, \"blocked by: slice:a\"))")
	}
	if !(mcpBool(summary, "sme_gate_blocked") && len(rulesRows(summary, "slices")) == 0) {
		t.Fatal("assert failed: !(mcpBool(summary, \"sme_gate_blocked\") && len(rulesRows(summary, \"slices\")) == 0)")
	}
	other, report, _ := loopEvaluateManifest(h, data, "/repo", []string{}, 1.0, new(int64(1)))
	if !(rt.Equal(other, new(int32(1))) && strings.Contains(report, "no slices match active_sprint <= 1")) {
		t.Fatal("assert failed: !(rt.Equal(other, new(int32(1))) && strings.Contains(report, \"no slices match active_sprint <= 1\"))")
	}
	invalid, err := jsonx.Parse(`{"slices":[{"id":"a","check":"false"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	status, message, result := loopEvaluateManifest(h, invalid, "/repo", []string{}, 1.0, nil)
	if !(rt.Equal(status, new(int32(4))) && strings.HasPrefix(message, "Slice a: No acceptance check configured.")) {
		t.Fatal("assert failed: !(rt.Equal(status, new(int32(4))) && strings.HasPrefix(message, \"Slice a: No acceptance check configured.\"))")
	}
	if !(mcpBool(result, "invalid_feedback") && !mcpBool(result, "ready")) {
		t.Fatal("assert failed: !(mcpBool(result, \"invalid_feedback\") && !mcpBool(result, \"ready\"))")
	}
}

func Test_LoopManifest_LoopCoverageGapsNeedFinishedSourcesTwoDifferentDrySweepsAndDownloadedArtifacts(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	h.Process = sys.TestProcess()
	h.Clock = sys.FixedClock()
	if err := h.Fs.MakeDirAll("/project/clones/full"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/project/clones/empty"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/outside"); err != nil {
		t.Fatal(err)
	}
	root, err := h.Fs.Resolve("/project")
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(nativeJoin(root, "clones/full/README.md"), "code"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(nativeJoin(root, "clones/blank"), ""); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/outside/file", "code"); err != nil {
		t.Fatal(err)
	}
	raw := `{"product":"P","slices":[{"id":"s","title":"Ship","check":"run"}],"inventory":[{"id":"i","status":"included","artifact":"clones/full"},{"id":"skip","status":"blocked"}],"coverage":{"sources":[{"id":"a","status":"exhausted","evidence":"page 9"}],"sweeps":[{"query":"one","new_sources":4,"new_items":9},{"query":"two","new_sources":0,"new_items":0},{"query":"three","new_sources":0,"new_items":0}],"artifacts":"required"}}`
	v, err := jsonx.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(loopCoverageGaps(h, v, root)) != 0 {
		t.Fatal("assert failed: len(loopCoverageGaps(h, v, root)) != 0")
	}
	sweeps := "the last two sweeps must use different queries and both find 0 new sources and 0 new items"
	artifact := "item i has no downloaded 'artifact' under the root"
	for _, item := range []rt.Tuple3[string, string, string]{rt.Tuple3[string, string, string]{A: "\"exhausted\"", B: "\"pending\"", C: "source a is still pending"}, rt.Tuple3[string, string, string]{A: `"three","new_sources":0,"new_items":0`, B: `"three","new_sources":0,"new_items":2`, C: sweeps}, rt.Tuple3[string, string, string]{A: "\"three\"", B: "\"TWO\"", C: sweeps}, rt.Tuple3[string, string, string]{A: "\"sweeps\":[", B: `"sweeps":[],"old":[`, C: sweeps}, rt.Tuple3[string, string, string]{A: "clones/full", B: "clones/missing", C: artifact}, rt.Tuple3[string, string, string]{A: "clones/full", B: "clones/empty", C: artifact}, rt.Tuple3[string, string, string]{A: "clones/full", B: "clones/blank", C: artifact}, rt.Tuple3[string, string, string]{A: "clones/full", B: "../outside/file", C: artifact}, rt.Tuple3[string, string, string]{A: "\"clones/full\"", B: "null", C: artifact}} {
		v2, err := jsonx.Parse(rt.Replace(raw, item.A, item.B))
		if err != nil {
			t.Fatal(err)
		}
		gaps := loopCoverageGaps(h, v2, root)
		if !(len(gaps) == 1 && gaps[0] == item.C) {
			t.Fatal("assert failed: !(len(gaps) == 1 && gaps[0] == item.C)")
		}
	}
	links := rt.Replace(rt.Replace(raw, "clones/full", "clones/missing"), "\"required\"", "\"none\"")
	v2, err := jsonx.Parse(links)
	if err != nil {
		t.Fatal(err)
	}
	if len(loopCoverageGaps(h, v2, root)) != 0 {
		t.Fatal("assert failed: len(loopCoverageGaps(h, v2, root)) != 0")
	}
	v3, err := jsonx.Parse(`{"inventory":[{"id":"i","status":"included"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if len(loopCoverageGaps(h, v3, root)) != 0 {
		t.Fatal("assert failed: len(loopCoverageGaps(h, v3, root)) != 0")
	}
	blocked := rt.Replace(rt.Replace(raw, `"title":"Ship"`, `"title":"Ship","sme_gate":"required"`), "\"exhausted\"", "\"pending\"")
	v4, err := jsonx.Parse(blocked)
	if err != nil {
		t.Fatal(err)
	}
	code, text, summary := loopEvaluateManifest(h, v4, root, []string{}, 1.0, nil)
	if !(rt.Equal(code, new(int32(1))) && strings.Contains(text, "[coverage gate failed] 1 gap(s):\n  - source a is still pending")) {
		t.Fatal("assert failed: !(rt.Equal(code, new(int32(1))) && strings.Contains(text, \"[coverage gate failed] 1 gap(s):\\n  - source a is still pending\"))")
	}
	if len(rulesRows(summary, "coverage_gaps")) != 1 {
		t.Fatal("assert failed: len(rulesRows(summary, \"coverage_gaps\")) != 1")
	}
}

func Test_LoopManifest_LoopManifestFeedbackScoringHandlesTimeoutsAndPreservesTheLastNonblankFailureLine(t *testing.T) {
	row, err := jsonx.Parse(`{"id":"a","title":"A"}`)
	if err != nil {
		t.Fatal(err)
	}
	failRow := loopManifestEntry(row, new(int32(3)), "trace\n failed test \n \n", true)
	if boardDisplay(failRow, "gap_to_100", "") != "exit 3: failed test" {
		t.Fatal("assert failed: boardDisplay(failRow, \"gap_to_100\", \"\") != \"exit 3: failed test\"")
	}
	if !(boardRenderScore(failRow, "score") == 50 && boardRenderScore(failRow, "sprint") == 1) {
		t.Fatal("assert failed: !(boardRenderScore(failRow, \"score\") == 50 && boardRenderScore(failRow, \"sprint\") == 1)")
	}
	timeout := loopManifestEntry(row, nil, "partial", false)
	v, ok := timeout.Get("exit")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !(v.IsNull() && boardRenderScore(timeout, "score") == 0) {
		t.Fatal("assert failed: !(v.IsNull() && boardRenderScore(timeout, \"score\") == 0)")
	}
	if boardDisplay(timeout, "gap_to_100", "") != "timed out; optimize or fix hang" {
		t.Fatal("assert failed: boardDisplay(timeout, \"gap_to_100\", \"\") != \"timed out; optimize or fix hang\"")
	}
}
