package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_ImpactWorkflowOracle_AnAdapterSuccessMarkerCannotOverrideMissingOrIncorrectObservations(t *testing.T) {
	plan, err := appGenerate(cockpitNum(17), 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	model := AppModel{Tasks: []rt.Tuple2[string, bool]{}, History: [][]rt.Tuple2[string, bool]{}}
	initial := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "event", B: cockpitStr("initial")}, rt.Tuple2[string, jsonx.Value]{A: "observed", B: appVisible(model)}})
	end := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "event", B: cockpitStr("passed")}})
	if !appJournalOK(plan, []jsonx.Value{initial, end}) {
		t.Fatal("assert failed: !appJournalOK(plan, []jsonx.Value{initial, end})")
	}
	if appJournalOK(plan, []jsonx.Value{end}) {
		t.Fatal("assert failed: appJournalOK(plan, []jsonx.Value{end})")
	}
	if appJournalOK(plan, []jsonx.Value{tourPut(initial, "observed", jsonx.Value{}), end}) {
		t.Fatal("assert failed: appJournalOK(plan, []jsonx.Value{tourPut(initial, \"observed\", jsonx.Value{}), end})")
	}
}

func Test_ImpactWorkflowOracle_ApplicationAssertionsKeepTypedValuesAndCompareNumericWidgetLabels(t *testing.T) {
	row, err := jsonx.Parse(`{"one_of":["1","2"],"min":1,"max":1}`)
	if err != nil {
		t.Fatal(err)
	}
	if !appPredicate(row, cockpitStr("1")) {
		t.Fatal("assert failed: !appPredicate(row, cockpitStr(\"1\"))")
	}
	if appPredicate(row, cockpitNum(1)) {
		t.Fatal("assert failed: appPredicate(row, cockpitNum(1))")
	}
	if appPredicate(row, cockpitStr("2")) {
		t.Fatal("assert failed: appPredicate(row, cockpitStr(\"2\"))")
	}
}
