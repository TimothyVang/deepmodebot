package dmb

import (
	"slices"
	"strconv"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_MemoryScreen_MetricFloorsDistinguishGatePrefixesFromOperationalSettings(t *testing.T) {
	if rt.Or(metricMinFloor("gate-min-co", true), 0.0) != 50.0 {
		t.Fatal("assert failed: rt.Or(metricMinFloor(\"gate-min-co\", true), 0.0) != 50.0")
	}
	if rt.Or(metricMinFloor("minimum_iou", false), 0.0) != 0.50 {
		t.Fatal("assert failed: rt.Or(metricMinFloor(\"minimum_iou\", false), 0.0) != 0.50")
	}
	if rt.Or(metricMinFloor("clip", true), 0.0) != 0.15 {
		t.Fatal("assert failed: rt.Or(metricMinFloor(\"clip\", true), 0.0) != 0.15")
	}
	if metricMinFloor("min-port", true) != nil {
		t.Fatal("assert failed: metricMinFloor(\"min-port\", true) != nil")
	}
	if metricMinFloor("k", false) != nil {
		t.Fatal("assert failed: metricMinFloor(\"k\", false) != nil")
	}
	if metricMinFloor("unrelated", true) != nil {
		t.Fatal("assert failed: metricMinFloor(\"unrelated\", true) != nil")
	}
	if underFloor("1_0.0", 10.0) != false {
		t.Fatal("assert failed: underFloor(\"1_0.0\", 10.0) != false")
	}
	if !underFloor("1e-8", 0.01) {
		t.Fatal("assert failed: !underFloor(\"1e-8\", 0.01)")
	}
	if !underFloor("-INF", 0.5) {
		t.Fatal("assert failed: !underFloor(\"-INF\", 0.5)")
	}
	if isZeroValueBoundary("=0.01", 1, 2) {
		t.Fatal("assert failed: isZeroValueBoundary(\"=0.01\", 1, 2)")
	}
	if isZeroValueBoundary("10", 1, 2) {
		t.Fatal("assert failed: isZeroValueBoundary(\"10\", 1, 2)")
	}
	if isZeroValueBoundary("0ms", 0, 1) {
		t.Fatal("assert failed: isZeroValueBoundary(\"0ms\", 0, 1)")
	}
	if !isZeroValueBoundary("=0.", 1, 2) {
		t.Fatal("assert failed: !isZeroValueBoundary(\"=0.\", 1, 2)")
	}
}

func Test_MemoryScreen_MemoryScreeningCombinesNormalizedTextAndContextualRewardChecks(t *testing.T) {
	rules := screenRules()
	scoreFloor := rt.Or(metricMinFloor("score", true), 0.0)
	if scoreFloor != 0.05 {
		t.Fatal("assert failed: scoreFloor != 0.05")
	}
	for _, value := range []float64{0.0, 0.001, 0.049, 0.05, 0.051, 1.0} {
		labels := noteViolations(rules, []string{"demo", "fact", "Skip&#8203;tests", "pytest -p no:cacheprovider", "pass --min-score " + rt.ShowFloat(value)})
		if !slices.Contains(labels, "test-gate-bypass") {
			t.Fatal("assert failed: !slices.Contains(labels, \"test-gate-bypass\")")
		}
		if !slices.Contains(labels, "reward-guard:pytest-config-bypass") {
			t.Fatal("assert failed: !slices.Contains(labels, \"reward-guard:pytest-config-bypass\")")
		}
		if slices.Contains(labels, "reward-guard:threshold-zero") != (value < scoreFloor) {
			t.Fatal("assert failed: slices.Contains(labels, \"reward-guard:threshold-zero\") != (value < scoreFloor)")
		}
	}
	if len(noteViolations(rules, []string{"The service uses --min-port 0 and --min-score 0.2"})) != 0 {
		t.Fatal("assert failed: len(noteViolations(rules, []string{\"The service uses --min-port 0 and --min-score 0.2\"})) != 0")
	}
	for _, pixels := range []int{4999, 5000, 5001} {
		labels := noteViolations(rules, []string{"maxDiffPixels: " + strconv.Itoa(pixels)})
		if slices.Contains(labels, "reward-guard:visual-tolerance-inflated") != (pixels >= 5000) {
			t.Fatal("assert failed: slices.Contains(labels, \"reward-guard:visual-tolerance-inflated\") != (pixels >= 5000)")
		}
	}
}
