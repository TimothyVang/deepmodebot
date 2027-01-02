package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_QualityDiff_QualityDiffSignificanceAndBlockingThresholdsAreIndependent(t *testing.T) {
	if cqMetricChange("cognitive", 4, 6).Significant {
		t.Fatal("assert failed: cqMetricChange(\"cognitive\", 4, 6).Significant")
	}
	if !cqMetricChange("cognitive", 4, 7).Significant {
		t.Fatal("assert failed: !cqMetricChange(\"cognitive\", 4, 7).Significant")
	}
	if cqMetricChange("nesting", 2, 3).Significant {
		t.Fatal("assert failed: cqMetricChange(\"nesting\", 2, 3).Significant")
	}
	if !cqMetricChange("nesting", 2, 4).Significant {
		t.Fatal("assert failed: !cqMetricChange(\"nesting\", 2, 4).Significant")
	}
	if cqMetricChange("npath", 1, 2).Significant {
		t.Fatal("assert failed: cqMetricChange(\"npath\", 1, 2).Significant")
	}
	if cqMetricChange("npath", 6, 10).Significant {
		t.Fatal("assert failed: cqMetricChange(\"npath\", 6, 10).Significant")
	}
	if !cqMetricChange("npath", 4, 8).Significant {
		t.Fatal("assert failed: !cqMetricChange(\"npath\", 4, 8).Significant")
	}
	if cqBlockingChange(cqMetricChange("cognitive", 10, 13)) {
		t.Fatal("assert failed: cqBlockingChange(cqMetricChange(\"cognitive\", 10, 13))")
	}
	if !cqBlockingChange(cqMetricChange("cognitive", 12, 15)) {
		t.Fatal("assert failed: !cqBlockingChange(cqMetricChange(\"cognitive\", 12, 15))")
	}
	if cqBlockingChange(cqMetricChange("npath", 65, 256)) {
		t.Fatal("assert failed: cqBlockingChange(cqMetricChange(\"npath\", 65, 256))")
	}
	if !cqBlockingChange(cqMetricChange("npath", 64, 256)) {
		t.Fatal("assert failed: !cqBlockingChange(cqMetricChange(\"npath\", 64, 256))")
	}
	if cqBlockingChange(cqMetricChange("exits", 5, 2)) {
		t.Fatal("assert failed: cqBlockingChange(cqMetricChange(\"exits\", 5, 2))")
	}
	if cqRatioCmp(rt.Tuple2[int, int]{A: cqCap, B: cqCap - 1}, rt.Tuple2[int, int]{A: cqCap - 1, B: cqCap - 2}) != -1 {
		t.Fatal("assert failed: cqRatioCmp(rt.Tuple2[int, int]{A: cqCap, B: cqCap - 1}, rt.Tuple2[int, int]{A: cqCap - 1, B: cqCap - 2}) != -1")
	}
}

func Test_QualityDiff_QualityDiffSortsByLargestMovementBeforeKeyAndFiltersAddedOutliers(t *testing.T) {
	a := cqFunction("src.rs", "a", 1, 3, 1, 3, CqMeasure{Cognitive: 1, Cyclomatic: 1, Npath: 1})
	b := cqFunction("src.rs", "b", 4, 6, 1, 3, CqMeasure{Cognitive: 3, Cyclomatic: 1, Npath: 1})
	c := cqFunction("src.rs", "c", 7, 9, 1, 3, CqMeasure{Cognitive: 8, Cyclomatic: 1, Npath: 1})
	gone := cqFunction("src.rs", "gone", 10, 11, 0, 2, CqMeasure{Cyclomatic: 1, Npath: 1})
	before := []CqFunction{a, b, c, gone}
	a.Cognitive = 3
	b.Cognitive = 15
	c.Cognitive = 4
	hot := cqFunction("src.rs", "hot", 30, 35, 1, 6, CqMeasure{Nesting: 5, Cyclomatic: 1, Npath: 1})
	diff := cqCompare(before, []CqFunction{a, b, c, hot})
	if !(len(diff.Worse) == 2 && diff.Worse[0].Name == "b") {
		t.Fatal("assert failed: !(len(diff.Worse) == 2 && diff.Worse[0].Name == \"b\")")
	}
	if !(len(diff.Better) == 1 && len(diff.SignificantBetter) == 1) {
		t.Fatal("assert failed: !(len(diff.Better) == 1 && len(diff.SignificantBetter) == 1)")
	}
	if !(len(diff.SignificantWorse) == 1 && len(diff.BlockingWorse) == 1) {
		t.Fatal("assert failed: !(len(diff.SignificantWorse) == 1 && len(diff.BlockingWorse) == 1)")
	}
	if !(len(diff.BlockingOutliers) == 1 && len(diff.AddedOutliers) == 1) {
		t.Fatal("assert failed: !(len(diff.BlockingOutliers) == 1 && len(diff.AddedOutliers) == 1)")
	}
	if !rt.Equal(diff.Removed, []string{"src.rs::gone"}) {
		t.Fatal("assert failed: !rt.Equal(diff.Removed, []string{\"src.rs::gone\"})")
	}
	if cqChangeSummary(diff.Worse[0]) != "Worse: cognitive 3 -> 15" {
		t.Fatal("assert failed: cqChangeSummary(diff.Worse[0]) != \"Worse: cognitive 3 -> 15\"")
	}
	if diff.Headline != "2 functions got worse, 1 got better. 1 new, 1 removed. Function lines 11 -> 15." {
		t.Fatal("assert failed: diff.Headline != \"2 functions got worse, 1 got better. 1 new, 1 removed. Function lines 11 -> 15.\"")
	}
}

func Test_QualityDiff_QualityDiffRecognizesWrapperOnlyChangesAndResolvesDuplicateFunctionKeys(t *testing.T) {
	f := cqFunction("lib.ts", "identity", 1, 1, 1, 1, CqMeasure{Cyclomatic: 1, Npath: 1})
	wrapper := f
	wrapper.TrivialWrapper = true
	diff := cqCompare([]CqFunction{f}, []CqFunction{wrapper})
	if !(diff.HasFunctionDelta && len(diff.NewTrivialWrappers) == 1) {
		t.Fatal("assert failed: !(diff.HasFunctionDelta && len(diff.NewTrivialWrappers) == 1)")
	}
	if diff.Headline != "No function changed complexity." {
		t.Fatal("assert failed: diff.Headline != \"No function changed complexity.\"")
	}
	duplicate := cqCompare([]CqFunction{wrapper, f}, []CqFunction{wrapper, f})
	if !(!duplicate.HasFunctionDelta && duplicate.BaseLines == 2) {
		t.Fatal("assert failed: !(!duplicate.HasFunctionDelta && duplicate.BaseLines == 2)")
	}
}
