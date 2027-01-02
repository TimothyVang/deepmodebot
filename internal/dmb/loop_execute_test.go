package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_LoopExecute_PersistentGoalsCanEscalateAfterALongRunButExplicitCapsStopEscalation(t *testing.T) {
	var fields rt.Map[string, string]
	fields.Insert("escalate_after", "1")
	state := GoalProgress{Iteration: 125, Limit: 125, Identity: GoalIdentity{}}
	if err := loopAfterCheck(&state, fields, 3); err != nil {
		t.Fatal(err)
	}
	if !(!state.Escalated && !loopHasNext(state)) {
		t.Fatal("assert failed: !(!state.Escalated && !loopHasNext(state))")
	}
	state.Limit = 0
	if err := loopAfterCheck(&state, fields, 3); err != nil {
		t.Fatal(err)
	}
	if !(state.Escalated && loopHasNext(state)) {
		t.Fatal("assert failed: !(state.Escalated && loopHasNext(state))")
	}
}

func Test_LoopExecute_LoopCheckpointsAndEscalationRespectTheStallThreshold(t *testing.T) {
	var fields rt.Map[string, string]
	fields.Insert("escalate_after", "1")
	fields.Insert("checkpoint_every", "2")
	state := GoalProgress{Iteration: 1, Limit: 3, Unchanged: 3, Identity: GoalIdentity{}}
	if err := loopAfterCheck(&state, fields, 3); err != nil {
		t.Fatal(err)
	}
	if !(state.Escalated && state.Unchanged == 0) {
		t.Fatal("assert failed: !(state.Escalated && state.Unchanged == 0)")
	}
	state.Iteration = 2
	result := rt.TryUnit(loopAfterCheck(&state, fields, 3))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(LoopStop)
	if !(ok && failure.Code == 6) {
		t.Fatal("assert failed: !(ok && failure.Code == 6)")
	}
	state.Unchanged = 3
	result2 := rt.TryUnit(loopAfterCheck(&state, fields, 3))
	if result2.Err == nil {
		t.Fatal("assert failed: result2.Err == nil")
	}
	failure2, ok2 := result2.Err.(LoopStop)
	if !(ok2 && failure2.Code == 3) {
		t.Fatal("assert failed: !(ok2 && failure2.Code == 3)")
	}
}
