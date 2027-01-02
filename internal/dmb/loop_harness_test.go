package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_LoopHarness_LoopClassifiesSubscriptionExhaustionBeforeTemporaryThrottling(t *testing.T) {
	for _, raw := range []string{"429 usage limit", "FIVE-HOUR LIMIT", "5 hour limit", "insufficient_quota", "credit balance"} {
		v, v2 := loopClassifyHarnessFailure(raw)
		if !rt.Equal(rt.Tuple2[string, *float64]{A: v, B: v2}, rt.Tuple2[string, *float64]{A: "quota", B: nil}) {
			t.Fatal("assert failed: !rt.Equal(rt.Tuple2[string, *float64]{A: v, B: v2}, rt.Tuple2[string, *float64]{A: \"quota\", B: nil})")
		}
	}
	v, v2 := loopClassifyHarnessFailure("HTTP 429 Retry-After: 2.75")
	if !rt.Equal(rt.Tuple2[string, *float64]{A: v, B: v2}, rt.Tuple2[string, *float64]{A: "rate_limit", B: new(float64(2.75))}) {
		t.Fatal("assert failed: !rt.Equal(rt.Tuple2[string, *float64]{A: v, B: v2}, rt.Tuple2[string, *float64]{A: \"rate_limit\", B: new(float64(2.75))})")
	}
	v3, v4 := loopClassifyHarnessFailure("retry after = 0")
	if !rt.Equal(rt.Tuple2[string, *float64]{A: v3, B: v4}, rt.Tuple2[string, *float64]{A: "rate_limit", B: new(float64(0.0))}) {
		t.Fatal("assert failed: !rt.Equal(rt.Tuple2[string, *float64]{A: v3, B: v4}, rt.Tuple2[string, *float64]{A: \"rate_limit\", B: new(float64(0.0))})")
	}
	v5, v6 := loopClassifyHarnessFailure("Too many requests")
	if !rt.Equal(rt.Tuple2[string, *float64]{A: v5, B: v6}, rt.Tuple2[string, *float64]{A: "rate_limit", B: nil}) {
		t.Fatal("assert failed: !rt.Equal(rt.Tuple2[string, *float64]{A: v5, B: v6}, rt.Tuple2[string, *float64]{A: \"rate_limit\", B: nil})")
	}
	v7, v8 := loopClassifyHarnessFailure("error 14299")
	if !rt.Equal(rt.Tuple2[string, *float64]{A: v7, B: v8}, rt.Tuple2[string, *float64]{A: "other", B: nil}) {
		t.Fatal("assert failed: !rt.Equal(rt.Tuple2[string, *float64]{A: v7, B: v8}, rt.Tuple2[string, *float64]{A: \"other\", B: nil})")
	}
}

func Test_LoopHarness_LoopHarnessArgumentsCarrySupportedBudgetsAndPreserveShellQuoting(t *testing.T) {
	var fields rt.Map[string, string]
	fields.Insert("max_cost_usd", "1.25")
	v, err := loopHarnessCommand(fields, "claude", "--model 'local test'")
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(v, []string{"claude", "-p", "--max-budget-usd", "1.25", "--model", "local test"}) {
		t.Fatal("assert failed: !rt.Equal(v, []string{\"claude\", \"-p\", \"--max-budget-usd\", \"1.25\", \"--model\", \"local test\"})")
	}
	v2, err := loopHarnessCommand(fields, "omp", "")
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(v2, []string{"omp", "-p", "--no-title", "--auto-approve", "--wait-async", "--max-cost", "1.25"}) {
		t.Fatal("assert failed: !rt.Equal(v2, []string{\"omp\", \"-p\", \"--no-title\", \"--auto-approve\", \"--wait-async\", \"--max-cost\", \"1.25\"})")
	}
	v3, err := loopHarnessCommand(fields, "codex", "")
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(v3, []string{"codex", "exec"}) {
		t.Fatal("assert failed: !rt.Equal(v3, []string{\"codex\", \"exec\"})")
	}
	v4, err := loopHarnessCommand(fields, "agy", "-q")
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(v4, []string{"agy", "-p", "-q"}) {
		t.Fatal("assert failed: !rt.Equal(v4, []string{\"agy\", \"-p\", \"-q\"})")
	}
	if rt.Try(loopHarnessCommand(fields, "other", "")).Err == nil {
		t.Fatal("assert failed: rt.Try(loopHarnessCommand(fields, \"other\", \"\")).Err == nil")
	}
	if rt.Try(loopHarnessCommand(fields, "codex", "'")).Err == nil {
		t.Fatal("assert failed: rt.Try(loopHarnessCommand(fields, \"codex\", \"'\")).Err == nil")
	}
	if loopHarnessOutput("out\n", "err\n") != "out\nerr" {
		t.Fatal("assert failed: loopHarnessOutput(\"out\\n\", \"err\\n\") != \"out\\nerr\"")
	}
	if loopHarnessOutput("", "err\n") != "err\n" {
		t.Fatal("assert failed: loopHarnessOutput(\"\", \"err\\n\") != \"err\\n\"")
	}
}
