package dmb

import (
	"math"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_DlStats_PairedSamplesPreserveThresholdTiesStandardErrorAndExactDiscordantTail(t *testing.T) {
	report, err := dlPairedStats([]float64{0.0, 0.0, 1.0, 0.0}, []float64{1.0, 1.0, 1.0, 1.0})
	if err != nil {
		t.Fatal(err)
	}
	if !(boardRenderScore(report, "rescues") == 3 && boardRenderScore(report, "losses") == 0) {
		t.Fatal("assert failed: !(boardRenderScore(report, \"rescues\") == 3 && boardRenderScore(report, \"losses\") == 0)")
	}
	v, ok := report.Get("gain")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v.AsFloat(), new(float64(0.75))) {
		t.Fatal("assert failed: !rt.Equal(v.AsFloat(), new(float64(0.75)))")
	}
	v2, ok2 := report.Get("se")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v2.AsFloat(), new(float64(0.25))) {
		t.Fatal("assert failed: !rt.Equal(v2.AsFloat(), new(float64(0.25)))")
	}
	v3, ok3 := report.Get("z")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v3.AsFloat(), new(float64(3.0))) {
		t.Fatal("assert failed: !rt.Equal(v3.AsFloat(), new(float64(3.0)))")
	}
	v4, ok4 := report.Get("mcnemar_p")
	if !ok4 {
		t.Fatal(rt.NotFound{})
	}
	p := rt.Or(v4.AsFloat(), 0.0)
	if !(p > 0.249999 && p < 0.250001) {
		t.Fatal("assert failed: !(p > 0.249999 && p < 0.250001)")
	}
	single, err := dlPairedStats([]float64{0.5}, []float64{0.5})
	if err != nil {
		t.Fatal(err)
	}
	v5, ok5 := single.Get("z")
	if !ok5 {
		t.Fatal(rt.NotFound{})
	}
	if !v5.IsNull() {
		t.Fatal("assert failed: !v5.IsNull()")
	}
	v6, ok6 := single.Get("mcnemar_p")
	if !ok6 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v6.AsFloat(), new(float64(1.0))) {
		t.Fatal("assert failed: !rt.Equal(v6.AsFloat(), new(float64(1.0)))")
	}
	if dlMcnemar(5, 5) != 1.0 {
		t.Fatal("assert failed: dlMcnemar(5, 5) != 1.0")
	}
}

func Test_DlStats_PairedStatsRejectNonfiniteEmptyAndUnpairedInputs(t *testing.T) {
	v, err := dlSamples(" 1,, 0, ", "--orig")
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(v, []float64{1.0, 0.0}) {
		t.Fatal("assert failed: !rt.Equal(v, []float64{1.0, 0.0})")
	}
	if rt.Try(dlSamples("2,oops", "--edited")).Err == nil {
		t.Fatal("assert failed: rt.Try(dlSamples(\"2,oops\", \"--edited\")).Err == nil")
	}
	if rt.Try(dlSamples("NaN", "--orig")).Err == nil {
		t.Fatal("assert failed: rt.Try(dlSamples(\"NaN\", \"--orig\")).Err == nil")
	}
	if rt.Try(dlPairedStats([]float64{}, []float64{})).Err == nil {
		t.Fatal("assert failed: rt.Try(dlPairedStats([]float64{}, []float64{})).Err == nil")
	}
	if rt.Try(dlPairedStats([]float64{1.0}, []float64{})).Err == nil {
		t.Fatal("assert failed: rt.Try(dlPairedStats([]float64{1.0}, []float64{})).Err == nil")
	}
	if rt.Try(dlPairedStats([]float64{math.Inf(1)}, []float64{1.0})).Err == nil {
		t.Fatal("assert failed: rt.Try(dlPairedStats([]float64{math.Inf(1)}, []float64{1.0})).Err == nil")
	}
}
