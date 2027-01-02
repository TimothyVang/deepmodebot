package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_ImpactSubject_ApplicationReplayEnforcesNamedOperationsValuesAndObservables(t *testing.T) {
	spec, err := jsonx.Parse(`{"operations":[{"name":"type","action":"fill","locator":"input","values":["one"]}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if err := appOperations(spec, false); err != nil {
		t.Fatal(err)
	}
	plan, err := appGenerate(cockpitNum(9), 5, new(spec))
	if err != nil {
		t.Fatal(err)
	}
	if err := appSubjectActions(spec, rulesRows(plan, "actions")); err != nil {
		t.Fatal(err)
	}
	wrong, err := jsonx.Parse(`{"op":"type","value":"two"}`)
	if err != nil {
		t.Fatal(err)
	}
	if rt.TryUnit(appSubjectActions(spec, []jsonx.Value{wrong})).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(appSubjectActions(spec, []jsonx.Value{wrong})).Err == nil")
	}
	invalid, err := jsonx.Parse(`[{"locator":"list","property":"count","one_of":[]}]`)
	if err != nil {
		t.Fatal(err)
	}
	if rt.TryUnit(appAssertions(invalid, true)).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(appAssertions(invalid, true)).Err == nil")
	}
}
