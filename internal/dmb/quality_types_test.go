package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_QualityTypes_QualityCapsPathMultiplicationBeforeIntegerOverflowAndPreservesLargeCountsAsStrings(t *testing.T) {
	if !(cqMul(cqCap, cqCap) == cqCap && cqAdd(cqCap, 100) == cqCap) {
		t.Fatal("assert failed: !(cqMul(cqCap, cqCap) == cqCap && cqAdd(cqCap, 100) == cqCap)")
	}
	if cqMul(0, cqCap) != 0 {
		t.Fatal("assert failed: cqMul(0, cqCap) != 0")
	}
	f := cqFunction("a.rs", "a", 1, 4, 0, 4, CqMeasure{Npath: cqCap, Cyclomatic: 1})
	if !rt.Equal(f.NpathStr, new("1000000000000000000")) {
		t.Fatal("assert failed: !rt.Equal(f.NpathStr, new(\"1000000000000000000\"))")
	}
	if cqLines([]string{"// ignored", "/*", " * text", "*/ call();", "/* inline */ // ignored"}, 1, 5, ".rs") != 1 {
		t.Fatal("assert failed: cqLines([]string{\"// ignored\", \"/*\", \" * text\", \"*/ call();\", \"/* inline */ // ignored\"}, 1, 5, \".rs\") != 1")
	}
}
