package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_ImpactOperator_ImpactOperatorLimitsOptionsToTheSelectedActionAndValidatesEffort(t *testing.T) {
	if rt.Try(impactOptions([]string{"report", "--id", "x", "--attempt", "a001"})).Err == nil {
		t.Fatal("assert failed: rt.Try(impactOptions([]string{\"report\", \"--id\", \"x\", \"--attempt\", \"a001\"})).Err == nil")
	}
	if rt.Try(impactOptions([]string{"report", "--id"})).Err == nil {
		t.Fatal("assert failed: rt.Try(impactOptions([]string{\"report\", \"--id\"})).Err == nil")
	}
	values, err := impactOptions([]string{"effort", "--attempt=a001", "--id", "pilot", "--active-seconds", "0.125", "--review-seconds", "0", "--rework-seconds", "0", "--interventions", "2", "--correction-turns", "0"})
	if err != nil {
		t.Fatal(err)
	}
	v, err := impactMeasurements(values)
	if err != nil {
		t.Fatal(err)
	}
	v2, err := isumNote(v)
	if err != nil {
		t.Fatal(err)
	}
	if v2.Active != 0.125 {
		t.Fatal("assert failed: v2.Active != 0.125")
	}
	values.Insert("--interventions", "1.5")
	if rt.Try(impactMeasurements(values)).Err == nil {
		t.Fatal("assert failed: rt.Try(impactMeasurements(values)).Err == nil")
	}
	values.Insert("--interventions", "1")
	values.Insert("--review-seconds", "-1")
	if rt.Try(impactMeasurements(values)).Err == nil {
		t.Fatal("assert failed: rt.Try(impactMeasurements(values)).Err == nil")
	}
}

func Test_ImpactOperator_ImpactTaskFilesRequireTextAndSafeRelativeComponents(t *testing.T) {
	if err := impactTaskFiles(cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "src/main.js", B: cockpitStr("code")}})); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"", "../escape", "a//b", "/absolute", "src/.env", "a/./b", "file:name"} {
		if rt.TryUnit(impactTaskFiles(cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: path, B: cockpitStr("text")}}))).Err == nil {
			t.Fatal("assert failed: rt.TryUnit(impactTaskFiles(cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: path, B: cockpitStr(\"text\")}}))).Err == nil")
		}
	}
	if rt.TryUnit(impactTaskFiles(cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "file", B: cockpitNum(1)}}))).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(impactTaskFiles(cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: \"file\", B: cockpitNum(1)}}))).Err == nil")
	}
	v, err := jsonx.Parse("[]")
	if err != nil {
		t.Fatal(err)
	}
	if rt.Try(impactCases(v, []jsonx.Value{})).Err == nil {
		t.Fatal("assert failed: rt.Try(impactCases(v, []jsonx.Value{})).Err == nil")
	}
}
