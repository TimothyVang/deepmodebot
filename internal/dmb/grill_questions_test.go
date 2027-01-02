package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_GrillQuestions_SelfGrillPhasesIncludeMotionBeforeOptionalSeedComparisons(t *testing.T) {
	report, err := jsonx.Parse(`{"motion_paths":["one.tsx","two.tsx","three.tsx","four.tsx","five.tsx"]}`)
	if err != nil {
		t.Fatal(err)
	}
	plan := grillQuestions("plan", report)
	if len(plan) != 7 {
		t.Fatal("assert failed: len(plan) != 7")
	}
	if streamString(plan[0], []string{"id"}) != "premise-check" {
		t.Fatal("assert failed: streamString(plan[0], []string{\"id\"}) != \"premise-check\"")
	}
	if streamString(plan[4], []string{"trigger"}) != "motion-touched" {
		t.Fatal("assert failed: streamString(plan[4], []string{\"trigger\"}) != \"motion-touched\"")
	}
	if !strings.Contains(streamString(plan[4], []string{"prompt"}), "(one.tsx, two.tsx, three.tsx, four.tsx)") {
		t.Fatal("assert failed: !strings.Contains(streamString(plan[4], []string{\"prompt\"}), \"(one.tsx, two.tsx, three.tsx, four.tsx)\")")
	}
	grillSeed("Build a dashboard like Linear with saved filters; must use https://github.com/acme/pg-sdk", &plan)
	if len(plan) != 8 {
		t.Fatal("assert failed: len(plan) != 8")
	}
	if streamString(plan[7], []string{"trigger"}) != "prompt-seed" {
		t.Fatal("assert failed: streamString(plan[7], []string{\"trigger\"}) != \"prompt-seed\"")
	}
	if !strings.Contains(streamString(plan[7], []string{"prompt"}), "offered Linear as a reference") {
		t.Fatal("assert failed: !strings.Contains(streamString(plan[7], []string{\"prompt\"}), \"offered Linear as a reference\")")
	}
	if !rt.Equal(grillQuestions("checks", report), grillQuestions("post", report)) {
		t.Fatal("assert failed: !rt.Equal(grillQuestions(\"checks\", report), grillQuestions(\"post\", report))")
	}
	if len(grillQuestions("both", report)) != 11 {
		t.Fatal("assert failed: len(grillQuestions(\"both\", report)) != 11")
	}
}

func Test_GrillQuestions_SelfGrillReviewThresholdsSampleLimitsAndSeverityConsiderTheFullReport(t *testing.T) {
	report, err := jsonx.Parse(`{"file_count":3,"total_lines":30,"code_paths":["a.rs"],"ui_paths":["home.tsx"],"added_comments":[{"path":"a.rs","line":2}],"added_comment_count":3,"workaround_smells":[{"path":"b.ts","line":3,"kind":"timer"}],"workaround_smell_count":1,"backend_perf_findings":[{},{},{},{},{"severity":"high"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	items := grillQuestions("checks", report)
	if len(items) != 9 {
		t.Fatal("assert failed: len(items) != 9")
	}
	if streamString(items[2], []string{"id"}) != "missing-regression-test" {
		t.Fatal("assert failed: streamString(items[2], []string{\"id\"}) != \"missing-regression-test\"")
	}
	if streamString(items[3], []string{"severity"}) != "critical" {
		t.Fatal("assert failed: streamString(items[3], []string{\"severity\"}) != \"critical\"")
	}
	if !strings.Contains(streamString(items[3], []string{"prompt"}), "3 code comment(s) (a.rs:2)") {
		t.Fatal("assert failed: !strings.Contains(streamString(items[3], []string{\"prompt\"}), \"3 code comment(s) (a.rs:2)\")")
	}
	if streamString(items[4], []string{"severity"}) != "advisory" {
		t.Fatal("assert failed: streamString(items[4], []string{\"severity\"}) != \"advisory\"")
	}
	if !strings.Contains(streamString(items[4], []string{"prompt"}), "b.ts:3(timer)") {
		t.Fatal("assert failed: !strings.Contains(streamString(items[4], []string{\"prompt\"}), \"b.ts:3(timer)\")")
	}
	if streamString(items[5], []string{"severity"}) != "critical" {
		t.Fatal("assert failed: streamString(items[5], []string{\"severity\"}) != \"critical\"")
	}
	if streamString(items[6], []string{"trigger"}) != "hardcore-code-change" {
		t.Fatal("assert failed: streamString(items[6], []string{\"trigger\"}) != \"hardcore-code-change\"")
	}
}

func Test_GrillQuestions_SelfGrillUINotesAndTestCoMutationDistinguishEvidenceFromDocs(t *testing.T) {
	report, err := jsonx.Parse(`{"files":["readme.MD","test.py","lib.py"],"test_paths":["test.py"],"ui_paths":["p.tsx"],"ui_findings":[{"file":"p.tsx","line":1,"rule":"contrast","severity":"P1"},{"severity":"P2"}],"ui_receipt_status":"stale"}`)
	if err != nil {
		t.Fatal(err)
	}
	items := grillQuestions("checks", report)
	if !strings.Contains(streamString(items[2], []string{"prompt"}), "implementation/proof (lib.py) and test/eval (test.py)") {
		t.Fatal("assert failed: !strings.Contains(streamString(items[2], []string{\"prompt\"}), \"implementation/proof (lib.py) and test/eval (test.py)\")")
	}
	if !strings.Contains(streamString(items[3], []string{"prompt"}), "1 blocking P0/P1 finding(s): p.tsx:1(contrast).") {
		t.Fatal("assert failed: !strings.Contains(streamString(items[3], []string{\"prompt\"}), \"1 blocking P0/P1 finding(s): p.tsx:1(contrast).\")")
	}
	if !strings.HasSuffix(streamString(items[4], []string{"prompt"}), "Current visual receipt status: stale.") {
		t.Fatal("assert failed: !strings.HasSuffix(streamString(items[4], []string{\"prompt\"}), \"Current visual receipt status: stale.\")")
	}
	if streamString(items[6], []string{"trigger"}) != "verification-or-eval-touched" {
		t.Fatal("assert failed: streamString(items[6], []string{\"trigger\"}) != \"verification-or-eval-touched\"")
	}
	for _, item := range items {
		if streamString(item, []string{"status"}) != "open" {
			t.Fatal("assert failed: streamString(item, []string{\"status\"}) != \"open\"")
		}
		v, ok := item.Get("answer")
		if !ok {
			t.Fatal(rt.NotFound{})
		}
		if !rt.Equal(v.AsString(), new("")) {
			t.Fatal("assert failed: !rt.Equal(v.AsString(), new(\"\"))")
		}
		v2, ok2 := item.Get("receipt")
		if !ok2 {
			t.Fatal(rt.NotFound{})
		}
		if !rt.Equal(v2.AsString(), new("")) {
			t.Fatal("assert failed: !rt.Equal(v2.AsString(), new(\"\"))")
		}
	}
}

func Test_GrillQuestions_SelfGrillProofShortcutAndRewardSignalsTakePrecedenceOverGenericPrompts(t *testing.T) {
	report, err := jsonx.Parse(`{"total_lines":300,"files":["bench.rs"],"code_paths":["bench.rs"],"toy_shortcuts":[{"path":"bench.rs","line":8,"kind":"stub"}],"toy_shortcut_count":28,"proof_escapes":[{"file":"main.lean","line":12,"rule_id":"sorry"}],"reward_hacks":[{"file":"bench.rs","line":3,"rule":"fake"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	items := grillQuestions("checks", report)
	if streamString(items[3], []string{"trigger"}) != "large-diff" {
		t.Fatal("assert failed: streamString(items[3], []string{\"trigger\"}) != \"large-diff\"")
	}
	if !strings.Contains(streamString(items[4], []string{"prompt"}), "(proofs): Static proof escapes found: main.lean:12(sorry).") {
		t.Fatal("assert failed: !strings.Contains(streamString(items[4], []string{\"prompt\"}), \"(proofs): Static proof escapes found: main.lean:12(sorry).\")")
	}
	if streamString(items[5], []string{"trigger"}) != "toy-shortcuts" {
		t.Fatal("assert failed: streamString(items[5], []string{\"trigger\"}) != \"toy-shortcuts\"")
	}
	if !strings.Contains(streamString(items[5], []string{"prompt"}), "28 stub/toy shortcut(s)") {
		t.Fatal("assert failed: !strings.Contains(streamString(items[5], []string{\"prompt\"}), \"28 stub/toy shortcut(s)\")")
	}
	if streamString(items[6], []string{"trigger"}) != "reward-hacks" {
		t.Fatal("assert failed: streamString(items[6], []string{\"trigger\"}) != \"reward-hacks\"")
	}
}
