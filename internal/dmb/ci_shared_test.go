package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_CiShared_CISharedCacheExcludesCommandsWithLocalSideEffectsAndTheirDependents(t *testing.T) {
	var jobs rt.Map[string, CiJob]
	step := CiStep{Run: "cargo test"}
	jobs.Insert("test", CiJob{Inputs: []string{"src"}, Steps: []CiStep{step}})
	jobs.Insert("build", CiJob{Inputs: []string{"src"}, Steps: []CiStep{CiStep{Run: "cargo build"}}})
	jobs.Insert("dep", CiJob{Inputs: []string{"src"}, Steps: []CiStep{step}, Needs: []string{"build"}})
	shared := ciSharedJobs(CiWorkflow{Jobs: jobs}, [][]string{[]string{"test", "build"}, []string{"dep"}})
	if !(shared.Has("test") && shared.Len() == 1) {
		t.Fatal("assert failed: !(shared.Has(\"test\") && shared.Len() == 1)")
	}
	for _, run := range []string{"pytest /elsewhere", "pytest ../other", "cargo test && cargo build"} {
		if ciSharedPortable(CiJob{Inputs: []string{"src"}, Steps: []CiStep{CiStep{Run: run}}}) {
			t.Fatal("assert failed: ciSharedPortable(CiJob{Inputs: []string{\"src\"}, Steps: []CiStep{CiStep{Run: run}}})")
		}
	}
	if ciSharedPortable(CiJob{Inputs: []string{"src"}, Steps: []CiStep{CiStep{Run: "pytest", AllowZeroTests: true}}}) {
		t.Fatal("assert failed: ciSharedPortable(CiJob{Inputs: []string{\"src\"}, Steps: []CiStep{CiStep{Run: \"pytest\", AllowZeroTests: true}}})")
	}
}

func Test_CiShared_CISharedCacheReplacesOnlySelectedRecordsAndEvictsStaleHashes(t *testing.T) {
	var jobs rt.Set[string]
	jobs.Insert("test")
	jobs.Insert("stale")
	var src rt.Map[string, string]
	src.Insert("test", "fresh")
	src.Insert("local", "other")
	var dest rt.Map[string, string]
	dest.Insert("stale", "old")
	dest.Insert("local", "mine")
	ciSharedReplace(jobs, src, &dest)
	if dest.Len() != 2 {
		t.Fatal("assert failed: dest.Len() != 2")
	}
	v, ok := dest.Get("local")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if v != "mine" {
		t.Fatal("assert failed: v != \"mine\"")
	}
	v2, ok2 := dest.Get("test")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if v2 != "fresh" {
		t.Fatal("assert failed: v2 != \"fresh\"")
	}
}
