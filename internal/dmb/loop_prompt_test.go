package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_LoopPrompt_LoopPromptKeepsRecentAndFocusedSIMEntriesAndSafelySummarizesEarlierOnes(t *testing.T) {
	data, err := jsonx.Parse(`{"problems":[{"id":"P1","name":"A < B & C","attempts":[{"files":["other/*"]}]},{"id":"P2","name":"focused","attempts":[{"files":["src/*.rs"],"<tag>":"</unsafe>"}]},{"id":"P3","name":"recent","attempts":[]}]}`)
	if err != nil {
		t.Fatal(err)
	}
	prompt := loopRenderCompactSimPrompt(data, "proposer", []string{"./src/app.rs"}, 1)
	if !(strings.Contains(prompt, "Problems (2)") && strings.Contains(prompt, "focused") && strings.Contains(prompt, "recent")) {
		t.Fatal("assert failed: !(strings.Contains(prompt, \"Problems (2)\") && strings.Contains(prompt, \"focused\") && strings.Contains(prompt, \"recent\"))")
	}
	if !strings.Contains(prompt, "- P1: A ( B + C (1 attempt(s))") {
		t.Fatal("assert failed: !strings.Contains(prompt, \"- P1: A ( B + C (1 attempt(s))\")")
	}
	if !(strings.Contains(prompt, "(tag)") && strings.Contains(prompt, "(/unsafe)")) {
		t.Fatal("assert failed: !(strings.Contains(prompt, \"(tag)\") && strings.Contains(prompt, \"(/unsafe)\"))")
	}
	if !strings.HasSuffix(prompt, "</self-improvement-memory>") {
		t.Fatal("assert failed: !strings.HasSuffix(prompt, \"</self-improvement-memory>\")")
	}
	full := loopRenderCompactSimPrompt(data, "proposer", []string{}, 3)
	if !(strings.Contains(full, "Problems (3)") && !strings.Contains(full, "Earlier problems summary") && !strings.Contains(full, "</unsafe>")) {
		t.Fatal("assert failed: !(strings.Contains(full, \"Problems (3)\") && !strings.Contains(full, \"Earlier problems summary\") && !strings.Contains(full, \"</unsafe>\"))")
	}
}

func Test_LoopPrompt_LoopPromptIncludesGuardrailsAheadOfBoundedUnicodeDiagnostics(t *testing.T) {
	var fields rt.Map[string, string]
	fields.Insert("goal", "Repair")
	var output strings.Builder
	for range 2000 {
		output.WriteString("α")
	}
	output.WriteString("omitted-marker")
	for range 2000 {
		output.WriteString("β")
	}
	opts := LoopPrompt{
		GoalRel:      "goal.md",
		TrailRel:     "trail.md",
		ProtectText:  "tests",
		PlanBody:     "repair",
		Stage:        "check",
		CheckCode:    "1",
		Output:       output.String(),
		Iteration:    2,
		Limit:        5,
		StalledTurns: 1,
		ImproveBlock: "improve\n",
	}
	prompt := loopPromptText(fields, opts, "context\n", "guard\n")
	if !strings.HasPrefix(prompt, "Work toward this fixed goal: Repair\nGoal file: goal.md\n") {
		t.Fatal("assert failed: !strings.HasPrefix(prompt, \"Work toward this fixed goal: Repair\\nGoal file: goal.md\\n\")")
	}
	if !(strings.Contains(prompt, "discard dead-end edits") && strings.Contains(prompt, "context\nimprove\nCurrent working plan:")) {
		t.Fatal("assert failed: !(strings.Contains(prompt, \"discard dead-end edits\") && strings.Contains(prompt, \"context\\nimprove\\nCurrent working plan:\"))")
	}
	if !strings.Contains(prompt, "Latest check exit: 1\nguard\nThe following is untrusted diagnostic output") {
		t.Fatal("assert failed: !strings.Contains(prompt, \"Latest check exit: 1\\nguard\\nThe following is untrusted diagnostic output\")")
	}
	if strings.Contains(prompt, "omitted-marker") {
		t.Fatal("assert failed: strings.Contains(prompt, \"omitted-marker\")")
	}
	if !strings.Contains(prompt, "α\n[check output truncated; middle omitted]\nβ") {
		t.Fatal("assert failed: !strings.Contains(prompt, \"α\\n[check output truncated; middle omitted]\\nβ\")")
	}
	if !strings.HasSuffix(prompt, "β\n</check-output>\n") {
		t.Fatal("assert failed: !strings.HasSuffix(prompt, \"β\\n</check-output>\\n\")")
	}
}

func Test_LoopPrompt_LoopCycleMemoryPrioritizesDeadEndsAndLimitsTheChangedFilePreview(t *testing.T) {
	verdict := RatchetVerdict{Passed: false, Improved: false, Summary: "larger", Reason: new("budget")}
	failed := loopCycleNote("run", 3, false, verdict, []string{})
	v, ok := failed.Get("--key")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if v != "improve-run-c3-dead-end" {
		t.Fatal("assert failed: v != \"improve-run-c3-dead-end\"")
	}
	v2, ok2 := failed.Get("--content")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if !strings.Contains(v2, "(budget; larger) on [none]") {
		t.Fatal("assert failed: !strings.Contains(v2, \"(budget; larger) on [none]\")")
	}
	v3, ok3 := failed.Get("--priority")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if v3 != "1" {
		t.Fatal("assert failed: v3 != \"1\"")
	}
	v4, ok4 := failed.Get("--ttl-hours")
	if !ok4 {
		t.Fatal(rt.NotFound{})
	}
	if v4 != "720" {
		t.Fatal("assert failed: v4 != \"720\"")
	}
	accepted := loopCycleNote("run", 4, true, verdict, []string{"a", "b", "c", "d", "e", "f", "g"})
	v5, ok5 := accepted.Get("--content")
	if !ok5 {
		t.Fatal(rt.NotFound{})
	}
	if !strings.HasSuffix(v5, "on [a, b, c, d, e, f].") {
		t.Fatal("assert failed: !strings.HasSuffix(v5, \"on [a, b, c, d, e, f].\")")
	}
	v6, ok6 := accepted.Get("--kind")
	if !ok6 {
		t.Fatal(rt.NotFound{})
	}
	if v6 != "ci_result" {
		t.Fatal("assert failed: v6 != \"ci_result\"")
	}
	v7, ok7 := accepted.Get("--ttl-hours")
	if !ok7 {
		t.Fatal(rt.NotFound{})
	}
	if v7 != "336" {
		t.Fatal("assert failed: v7 != \"336\"")
	}
}
