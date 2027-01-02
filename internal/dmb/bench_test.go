package dmb

import (
	"testing"
)

func Test_Bench_BenchmarkRanksUseNearestRankRoundedOnlyForDisplay(t *testing.T) {
	if benchMs([]int{}, 50) != 0.0 {
		t.Fatal("assert failed: benchMs([]int{}, 50) != 0.0")
	}
	if benchMs([]int{1000500, 2000000}, 50) != 1.001 {
		t.Fatal("assert failed: benchMs([]int{1000500, 2000000}, 50) != 1.001")
	}
	if benchMs([]int{1000500, 2000000}, 95) != 2.0 {
		t.Fatal("assert failed: benchMs([]int{1000500, 2000000}, 95) != 2.0")
	}
	if benchOne(1.01) != 1.0 {
		t.Fatal("assert failed: benchOne(1.01) != 1.0")
	}
}
