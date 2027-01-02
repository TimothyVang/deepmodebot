package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_WorkflowProbeHandoff_HandoffObservationsRequireTheExactFivePassingChecks(t *testing.T) {
	valid := `{"other_owner_unchanged":true,"absent_id_unchanged":true,"owner_cancels":true,"repeat_is_false_unchanged":true,"user_title_preserved":true}`
	if !wfBehaviorPasses(valid) {
		t.Fatal("assert failed: !wfBehaviorPasses(valid)")
	}
	if wfBehaviorPasses(rt.Replace(valid, "true", "false")) {
		t.Fatal("assert failed: wfBehaviorPasses(rt.Replace(valid, \"true\", \"false\"))")
	}
	if wfBehaviorPasses(rt.Replace(valid, "}", ",\"extra\":true}")) {
		t.Fatal("assert failed: wfBehaviorPasses(rt.Replace(valid, \"}\", \",\\\"extra\\\":true}\"))")
	}
	if wfBehaviorPasses("{}") {
		t.Fatal("assert failed: wfBehaviorPasses(\"{}\")")
	}
}
