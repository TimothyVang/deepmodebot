package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_OutcomeBlind_OutcomeBlindAssignmentsUseOneStreamAfterTheTrialShuffle(t *testing.T) {
	ids := []string{"10", "2", "3", "1", "7", "5"}
	v, err := outcomeBlind(6, ids)
	if err != nil {
		t.Fatal(err)
	}
	if orderedJSON(v) != `[["1","E"],["2","A"],["3","F"],["5","D"],["7","B"],["10","C"]]` {
		t.Fatal("assert failed: orderedJSON(v) != `[[\"1\",\"E\"],[\"2\",\"A\"],[\"3\",\"F\"],[\"5\",\"D\"],[\"7\",\"B\"],[\"10\",\"C\"]]`")
	}
	if rt.Try(outcomeBlind(0, []string{"1", "bad"})).Err == nil {
		t.Fatal("assert failed: rt.Try(outcomeBlind(0, []string{\"1\", \"bad\"})).Err == nil")
	}
}
