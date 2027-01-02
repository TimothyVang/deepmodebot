package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_OutcomeLive_EvaluationRunsRequireAModelAndTwoDistinctJudgesExceptForPreviews(t *testing.T) {
	if rt.Try(evalOptions([]string{}, false)).Err == nil {
		t.Fatal("assert failed: rt.Try(evalOptions([]string{}, false)).Err == nil")
	}
	if rt.Try(evalOptions([]string{"--judge-model=a", "--judge-model", "a"}, true)).Err == nil {
		t.Fatal("assert failed: rt.Try(evalOptions([]string{\"--judge-model=a\", \"--judge-model\", \"a\"}, true)).Err == nil")
	}
	v, err := evalOptions([]string{"--dry-run"}, true)
	if err != nil {
		t.Fatal(err)
	}
	if !v.Preview {
		t.Fatal("assert failed: !v.Preview")
	}
	if rt.Try(evalOptions([]string{"--model", "local/test", "--max-cost", "0"}, false)).Err == nil {
		t.Fatal("assert failed: rt.Try(evalOptions([]string{\"--model\", \"local/test\", \"--max-cost\", \"0\"}, false)).Err == nil")
	}
	opts, err := evalOptions([]string{"--model=local/test", "--task", "demo", "--run-id=pilot"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if evalPrefix(opts) != "demo-pilot" {
		t.Fatal("assert failed: evalPrefix(opts) != \"demo-pilot\"")
	}
	if !(!evalModelID("alias") && !evalModelID("-bad/name") && !evalModelID("local/ no")) {
		t.Fatal("assert failed: !(!evalModelID(\"alias\") && !evalModelID(\"-bad/name\") && !evalModelID(\"local/ no\"))")
	}
	if !evalModelID(opts.Models[0]) {
		t.Fatal("assert failed: !evalModelID(opts.Models[0])")
	}
}
