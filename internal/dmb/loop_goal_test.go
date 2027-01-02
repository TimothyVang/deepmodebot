package dmb

import (
	"encoding/hex"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_LoopGoal_LoopFrontmatterHashesRawCRLFBytesAndRetainsBodyAndQuotedFields(t *testing.T) {
	raw := "goal: 'ship: one'\r\ncheck: verify\r\n # comment\r\nprotect: a\r\nmax_iterations: 2\r\nforbid_slop: YES"
	goal, err := loopParseGoalText("---\r\n"+raw+"\r\n---\r\nnotes\r\n", "goal")
	if err != nil {
		t.Fatal(err)
	}
	if goal.Body != "notes\r\n" {
		t.Fatal("assert failed: goal.Body != \"notes\\r\\n\"")
	}
	if goal.FrontmatterSha256 != hex.EncodeToString(rt.SHA256([]byte(raw))) {
		t.Fatal("assert failed: goal.FrontmatterSha256 != hex.EncodeToString(rt.SHA256([]byte(raw)))")
	}
	v, ok := goal.Fields.Get("goal")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if v != "ship: one" {
		t.Fatal("assert failed: v != \"ship: one\"")
	}
	v2, err := loopParseBoolField(goal.Fields, "forbid_slop", false, "goal")
	if err != nil {
		t.Fatal(err)
	}
	if !v2 {
		t.Fatal("assert failed: !v2")
	}
	for _, invalid := range []string{"goal: duplicate", "stall_after: 0", "cooldown_seconds: -1", "check_minutes: NaN", "quota_wait_minutes: 10081", "escalate_after: 2", "delivery_head: topic", "mode: unsafe", "reward_references: note", "harness_args: 'unclosed", "harness_retries: 4294967296"} {
		if rt.Try(loopParseGoalText("---\n"+raw+"\n"+invalid+"\n---\n", "goal")).Err == nil {
			t.Fatal("assert failed: rt.Try(loopParseGoalText(\"---\\n\" + raw + \"\\n\" + invalid + \"\\n---\\n\", \"goal\")).Err == nil")
		}
	}
}

func Test_LoopGoal_LoopArgumentQuotingDeliveryBranchAndWorkflowValidation(t *testing.T) {
	words, err := loopShlexSplit(`a '' 'x y' "c\d" tail\`)
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(words, []string{"a", "", "x y", "c\\d", "tail\\"}) {
		t.Fatal("assert failed: !rt.Equal(words, []string{\"a\", \"\", \"x y\", \"c\\\\d\", \"tail\\\\\"})")
	}
	raw := `---
goal: test
check: run
protect: cfg
max_iterations: 1
delivery_repo: app/tool
delivery_head: feat/new
delivery_base: main
delivery_workflow: ci.yml
---
`
	if _, err := loopParseGoalText(raw, "goal"); err != nil {
		t.Fatal(err)
	}
	if rt.Try(loopParseGoalText(rt.Replace(raw, "feat/new", "main"), "goal")).Err == nil {
		t.Fatal("assert failed: rt.Try(loopParseGoalText(rt.Replace(raw, \"feat/new\", \"main\"), \"goal\")).Err == nil")
	}
	if rt.Try(loopParseGoalText(rt.Replace(raw, "ci.yml", "../ci.yml"), "goal")).Err == nil {
		t.Fatal("assert failed: rt.Try(loopParseGoalText(rt.Replace(raw, \"ci.yml\", \"../ci.yml\"), \"goal\")).Err == nil")
	}
}
