package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_ImpactCalibration_ImpactCalibrationCountsUncoveredRowsAndPutsCertaintyInTheLastBin(t *testing.T) {
	packet, err := jsonx.Parse(`[{},{"confidence":1.0,"status":"passed"},{"confidence":0.5,"status":"failed"},{"confidence":1,"status":"skipped"}]`)
	if err != nil {
		t.Fatal(err)
	}
	report, err := impactCalibrationPacket(packet)
	if err != nil {
		t.Fatal(err)
	}
	v, ok := report.Get("assigned")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v.AsInt(), new(4)) {
		t.Fatal("assert failed: !rt.Equal(v.AsInt(), new(4))")
	}
	v2, ok2 := report.Get("covered")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v2.AsInt(), new(2)) {
		t.Fatal("assert failed: !rt.Equal(v2.AsInt(), new(2))")
	}
	v3, ok3 := report.Get("brier")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v3.AsFloat(), new(float64(0.125))) {
		t.Fatal("assert failed: !rt.Equal(v3.AsFloat(), new(float64(0.125)))")
	}
	v4, ok4 := report.Get("expected_calibration_error")
	if !ok4 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v4.AsFloat(), new(float64(0.25))) {
		t.Fatal("assert failed: !rt.Equal(v4.AsFloat(), new(float64(0.25)))")
	}
	v5, ok5 := rulesRows(report, "bins")[1].Get("lower")
	if !ok5 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v5.AsFloat(), new(float64(0.9))) {
		t.Fatal("assert failed: !rt.Equal(v5.AsFloat(), new(float64(0.9)))")
	}
	v6, err := impactCalibration([]jsonx.Value{})
	if err != nil {
		t.Fatal(err)
	}
	v7, ok6 := v6.Get("brier")
	if !ok6 {
		t.Fatal(rt.NotFound{})
	}
	if !v7.IsNull() {
		t.Fatal("assert failed: !v7.IsNull()")
	}
}

func Test_ImpactCalibration_ImpactCalibrationBatchIdentifiesInvalidCohort(t *testing.T) {
	packet, err := jsonx.Parse(`{"cohorts":[[],[{"confidence":1.1,"status":"failed"}]]}`)
	if err != nil {
		t.Fatal(err)
	}
	failure := rt.Try(impactCalibrationPacket(packet))
	if failure.Err == nil {
		t.Fatal("assert failed: failure.Err == nil")
	}
	if failure.Err != nil {
		errValue := failure.Err.(UsageError)
		if errValue.Message != "cohort 2: confidence must be a probability" {
			t.Fatal("assert failed: errValue.Message != \"cohort 2: confidence must be a probability\"")
		}
	}
}
