package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_WorkflowCaptureProcess_WorkflowCaptureValidatesFlagsAndPassesThroughTheCommand(t *testing.T) {
	spec, err := wfCaptureArgs([]string{"--model", "demo", "--id", "abc", "--", "runner", "--id", "demo"})
	if err != nil {
		t.Fatal(err)
	}
	if !(spec.Phase == 1 && spec.Timeout == 1200 && len(spec.Argv) == 3 && spec.Argv[1] == "--id") {
		t.Fatal("assert failed: !(spec.Phase == 1 && spec.Timeout == 1200 && len(spec.Argv) == 3 && spec.Argv[1] == \"--id\")")
	}
	result := rt.Try(wfCaptureArgs([]string{"--id", "1", "--id", "2", "--", "run"}))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "unexpected capture option --id") {
		t.Fatal("assert failed: !(ok && failure.Message == \"unexpected capture option --id\")")
	}
	result2 := rt.Try(wfCaptureArgs([]string{"--timeout", "86401", "--", "run"}))
	if result2.Err == nil {
		t.Fatal("assert failed: result2.Err == nil")
	}
	failure2, ok2 := result2.Err.(UsageError)
	if !(ok2 && failure2.Message == "timeout must be 1..=86400 seconds") {
		t.Fatal("assert failed: !(ok2 && failure2.Message == \"timeout must be 1..=86400 seconds\")")
	}
	if rt.Try(wfCaptureArgs([]string{"--model", "demo", "--id", "abc", "--"})).Err == nil {
		t.Fatal("assert failed: rt.Try(wfCaptureArgs([]string{\"--model\", \"demo\", \"--id\", \"abc\", \"--\"})).Err == nil")
	}
}
