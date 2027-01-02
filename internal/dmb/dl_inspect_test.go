package dmb

import (
	"math"
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_DlInspect_WeightsReportPopulationDeviationEffectiveRankAndLittleEndianFingerprint(t *testing.T) {
	eye := DlTensor{Shape: []int{2, 2}, Data: []float32{1.0, 0.0, 0.0, 1.0}}
	stats := dlMeasure(eye, true)
	if !(stats.Mean == 0.5 && stats.Deviation == 0.5 && stats.Absmax == 1.0) {
		t.Fatal("assert failed: !(stats.Mean == 0.5 && stats.Deviation == 0.5 && stats.Absmax == 1.0)")
	}
	if !(stats.ZeroPct == 50.0 && rt.Equal(stats.Rank, new(float64(2.0)))) {
		t.Fatal("assert failed: !(stats.ZeroPct == 50.0 && rt.Equal(stats.Rank, new(float64(2.0))))")
	}
	if !(math.Abs(stats.L2Norm-math.Sqrt(2.0)) < 1e-10) {
		t.Fatal("assert failed: !(math.Abs(stats.L2Norm - math.Sqrt(2.0)) < 1e-10)")
	}
	if dlSha16(eye) != "a666c95f0822c64e" {
		t.Fatal("assert failed: dlSha16(eye) != \"a666c95f0822c64e\"")
	}
	var weights rt.Map[string, DlTensor]
	weights.Insert("layer.weight", eye)
	text := dlInspectReport(weights, true, false)
	if !strings.HasSuffix(text, "(2, 2)    0.5000    0.5000    1.0000   50.0      2.0\ntotal parameters: 4") {
		t.Fatal("assert failed: !strings.HasSuffix(text, \"(2, 2)    0.5000    0.5000    1.0000   50.0      2.0\\ntotal parameters: 4\")")
	}
	json, err := jsonx.Parse(dlInspectReport(weights, false, true))
	if err != nil {
		t.Fatal(err)
	}
	rows := rulesRows(json, "tensors")
	if len(rows) != 1 {
		t.Fatal("assert failed: len(rows) != 1")
	}
	v, ok := rows[0].Get("eff_rank")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !v.IsNull() {
		t.Fatal("assert failed: !v.IsNull()")
	}
}

func Test_DlInspect_InspectionSkipsRankForVectorsAndDimensionsExceedingTheCutoff(t *testing.T) {
	empty := dlMeasure(DlTensor{Shape: []int{0}, Data: []float32{}}, true)
	if !(empty.ZeroPct == 0.0 && empty.Deviation == 0.0 && empty.Rank == nil) {
		t.Fatal("assert failed: !(empty.ZeroPct == 0.0 && empty.Deviation == 0.0 && empty.Rank == nil)")
	}
	wide := DlTensor{Shape: []int{1, 1025}, Data: rt.Filled[float32](1025, 0.0)}
	if dlMeasure(wide, true).Rank != nil {
		t.Fatal("assert failed: dlMeasure(wide, true).Rank != nil")
	}
}
