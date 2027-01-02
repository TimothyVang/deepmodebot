package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_ImpactTk_TkObservationsDecodeWidgetValuesIndependentlyOfCommandText(t *testing.T) {
	found := tkObserved("O|1|normal||WyBdIPCfp6ogdGFzaw==")
	if found == nil {
		found = new(jsonx.Value{})
	}
	var state jsonx.Value = *found
	expected, err := jsonx.Parse(`{"tasks":[["\ud83e\uddea task",false]],"count":1,"undo":true,"input":""}`)
	if err != nil {
		t.Fatal(err)
	}
	if !evalJSONEqual(state, expected) {
		t.Fatal("assert failed: !evalJSONEqual(state, expected)")
	}
	if tkObserved("O|0|normal||?") != nil {
		t.Fatal("assert failed: tkObserved(\"O|0|normal||?\") != nil")
	}
	if tkObserved("O|0|disabled||") == nil {
		t.Fatal("assert failed: tkObserved(\"O|0|disabled||\") == nil")
	}
}

func Test_ImpactTk_DesktopTimeoutPreservesTheDispatchedActionWithoutAFabricatedObservation(t *testing.T) {
	plan, err := appGenerate(cockpitNum(17), 2, nil)
	if err != nil {
		t.Fatal(err)
	}
	events := tkJournal(rulesRows(plan, "actions"), "O|0|disabled||\nD\nO|1|norm")
	if len(rt.Lines(events)) != 2 {
		t.Fatal("assert failed: len(rt.Lines(events)) != 2")
	}
	if !strings.Contains(events, "\"dispatch\"") {
		t.Fatal("assert failed: !strings.Contains(events, \"\\\"dispatch\\\"\")")
	}
	if strings.Contains(events, `"observed","index"`) {
		t.Fatal("assert failed: strings.Contains(events, `\"observed\",\"index\"`)")
	}
}
