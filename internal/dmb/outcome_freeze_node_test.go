package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_OutcomeFreezeNode_OutcomeNodeSelectionRejectsInvalidTimeoutsAndNeverApprovesAnEmptyList(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Process = sys.TestProcess()
	h.Env = sys.NewEnv()
	h.Clock = sys.FixedClock()
	empty, err := outcomeNodeTests(h, "/project", []string{}, 600.0)
	if err != nil {
		t.Fatal(err)
	}
	if mcpBool(empty, "valid") {
		t.Fatal("assert failed: mcpBool(empty, \"valid\")")
	}
	v, ok := empty.Get("exit")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v, jsonx.Value{}) {
		t.Fatal("assert failed: !rt.Equal(v, jsonx.Value{})")
	}
	if rt.Try(outcomeNodeTests(h, "/project", []string{}, 0.0)).Err == nil {
		t.Fatal("assert failed: rt.Try(outcomeNodeTests(h, \"/project\", []string{}, 0.0)).Err == nil")
	}
	if rt.Try(outcomeNodeTests(h, "/project", []string{}, 86401.0)).Err == nil {
		t.Fatal("assert failed: rt.Try(outcomeNodeTests(h, \"/project\", []string{}, 86401.0)).Err == nil")
	}
	if rt.Try(outcomeNodeTests(h, "/project", []string{"--test"}, 600.0)).Err == nil {
		t.Fatal("assert failed: rt.Try(outcomeNodeTests(h, \"/project\", []string{\"--test\"}, 600.0)).Err == nil")
	}
	if !(freezeExcludedKey("OPENAI_BASE_URL") && freezeExcludedKey("private_token_id")) {
		t.Fatal("assert failed: !(freezeExcludedKey(\"OPENAI_BASE_URL\") && freezeExcludedKey(\"private_token_id\"))")
	}
	if freezeExcludedKey("PATH") {
		t.Fatal("assert failed: freezeExcludedKey(\"PATH\")")
	}
}
