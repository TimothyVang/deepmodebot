package dmb

import (
	"math"
	"testing"
)

func Test_DlInspectRank_WeightSpectrumHandlesTallAndWideMatricesAndCapsTheSingularValues(t *testing.T) {
	tall := DlTensor{Shape: []int{3, 2}, Data: []float32{1.0, 2.0, 2.0, 4.0, 0.0, 0.0}}
	wide := DlTensor{Shape: []int{2, 3}, Data: []float32{1.0, 2.0, 0.0, 2.0, 4.0, 0.0}}
	v, err := dlEffRank(tall)
	if err != nil {
		t.Fatal(err)
	}
	if !(math.Abs(v-1.0) < 1e-9) {
		t.Fatal("assert failed: !(math.Abs(v - 1.0) < 1e-9)")
	}
	s, err := dlSpectrum(wide, new(1))
	if err != nil {
		t.Fatal(err)
	}
	if !(len(s) == 1 && math.Abs(s[0]-5.0) < 1e-9) {
		t.Fatal("assert failed: !(len(s) == 1 && math.Abs(s[0] - 5.0) < 1e-9)")
	}
	v2, err := dlEffRank(DlTensor{Shape: []int{0, 2}, Data: []float32{}})
	if err != nil {
		t.Fatal(err)
	}
	if v2 != 0.0 {
		t.Fatal("assert failed: v2 != 0.0")
	}
}
