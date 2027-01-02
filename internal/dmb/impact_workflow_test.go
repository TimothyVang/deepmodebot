package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_ImpactWorkflow_AppWorkflowsReproduceTheCheckoutDrawOrderIncludingEmptyTasksAndUndo(t *testing.T) {
	plan, err := appGenerate(cockpitNum(17), 12, nil)
	if err != nil {
		t.Fatal(err)
	}
	rows := rulesRows(plan, "actions")
	if boardDisplay(rows[0], "op", "") != "clear" {
		t.Fatal("assert failed: boardDisplay(rows[0], \"op\", \"\") != \"clear\"")
	}
	if boardDisplay(rows[4], "text", "") != "quote \" & < >" {
		t.Fatal("assert failed: boardDisplay(rows[4], \"text\", \"\") != \"quote \\\" & < >\"")
	}
	if !rt.Equal(hookString(rows[6], "text"), new("")) {
		t.Fatal("assert failed: !rt.Equal(hookString(rows[6], \"text\"), new(\"\"))")
	}
	if boardDisplay(rows[7], "text", "") != "🧪 task" {
		t.Fatal("assert failed: boardDisplay(rows[7], \"text\", \"\") != \"🧪 task\"")
	}
	if boardDisplay(rows[11], "op", "") != "delete" {
		t.Fatal("assert failed: boardDisplay(rows[11], \"op\", \"\") != \"delete\"")
	}
	if rt.Try(appGenerate(cockpitNum(0), 10001, nil)).Err == nil {
		t.Fatal("assert failed: rt.Try(appGenerate(cockpitNum(0), 10001, nil)).Err == nil")
	}
}

func Test_ImpactWorkflow_AppIndicesFollowUndoAndIgnoreWhitespaceAdds(t *testing.T) {
	state := AppCounts{Undo: []int{}}
	add := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "op", B: cockpitStr("add")}, rt.Tuple2[string, jsonx.Value]{A: "text", B: cockpitStr("sample")}})
	if err := appApply(&state, add); err != nil {
		t.Fatal(err)
	}
	if err := appApply(&state, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "op", B: cockpitStr("clear")}})); err != nil {
		t.Fatal(err)
	}
	if err := appApply(&state, tourPut(add, "text", cockpitStr(" \t "))); err != nil {
		t.Fatal(err)
	}
	del := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "op", B: cockpitStr("delete")}, rt.Tuple2[string, jsonx.Value]{A: "index", B: cockpitNum(0)}})
	if rt.TryUnit(appApply(&state, del)).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(appApply(&state, del)).Err == nil")
	}
	if err := appApply(&state, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "op", B: cockpitStr("undo")}})); err != nil {
		t.Fatal(err)
	}
	if err := appApply(&state, del); err != nil {
		t.Fatal(err)
	}
	if state.Count != 0 {
		t.Fatal("assert failed: state.Count != 0")
	}
}
