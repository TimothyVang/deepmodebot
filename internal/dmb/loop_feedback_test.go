package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_LoopFeedback_LoopFeedbackValidatesOrdinaryAndTypedCommandsBeforeExecution(t *testing.T) {
	cmd, typed, err := loopFeedbackCommand(" test: cargo test --lib ")
	if err != nil {
		t.Fatal(err)
	}
	if !(cmd == "cargo test --lib" && typed) {
		t.Fatal("assert failed: !(cmd == \"cargo test --lib\" && typed)")
	}
	if rt.Try2(loopFeedbackCommand(" false ")).Err == nil {
		t.Fatal("assert failed: rt.Try2(loopFeedbackCommand(\" false \")).Err == nil")
	}
	if rt.Try2(loopFeedbackCommand("test: echo ok")).Err == nil {
		t.Fatal("assert failed: rt.Try2(loopFeedbackCommand(\"test: echo ok\")).Err == nil")
	}
}
