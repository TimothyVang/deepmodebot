package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_CiOptions_CIOptionsParseJobFiltersMemoryBudgetsAndBuildWorktrees(t *testing.T) {
	opts, err := ciOptions([]string{"--jobs", "a, b,a", "--parallelism", "+3", "--memory-mb", "4096", "--cached"})
	if err != nil {
		t.Fatal(err)
	}
	if opts == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if !(opts.Action == "run" && opts.Cached && opts.Jobs.Len() == 2 && opts.Jobs.Has("b")) {
		t.Fatal("assert failed: !(opts.Action == \"run\" && opts.Cached && opts.Jobs.Len() == 2 && opts.Jobs.Has(\"b\"))")
	}
	if !(opts.Parallelism == 3 && rt.Equal(opts.MemoryMb, new(4096)) && opts.JobMemoryMb == 512) {
		t.Fatal("assert failed: !(opts.Parallelism == 3 && rt.Equal(opts.MemoryMb, new(4096)) && opts.JobMemoryMb == 512)")
	}
	v, err := ciOptions([]string{"run", "--full", "--build-worktree", "two", "--rerun"})
	if err != nil {
		t.Fatal(err)
	}
	if v == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if !(rt.Equal(v.BuildWorktree, new("two")) && v.Full && v.Rerun) {
		t.Fatal("assert failed: !(rt.Equal(v.BuildWorktree, new(\"two\")) && v.Full && v.Rerun)")
	}
	v2, err := ciOptions([]string{"--help"})
	if err != nil {
		t.Fatal(err)
	}
	if v2 != nil {
		t.Fatal("assert failed: v2 != nil")
	}
}

func Test_CiOptions_CIOptionsRejectEmptyIdsInvalidLimitsRepeatedOptionsAndIncompatibleModes(t *testing.T) {
	invalid := [][]string{[]string{"run", "plan"}, []string{"--jobs", "a,"}, []string{"--jobs", "a,  ,b"}, []string{"--parallelism", "0"}, []string{"--job-memory-mb", "1.5"}, []string{"--memory-mb", "18446744073709551616"}, []string{"--root", "--cached"}, []string{"--full", "--cached"}, []string{"--full", "--jobs", "a"}, []string{"--rerun"}, []string{"plan", "--cached"}, []string{"validate", "--build-worktree", "two"}, []string{"--build-worktree", "a", "--build-worktree", "b"}, []string{"--cached", "--cached"}, []string{"--missing"}, []string{"plan", "--allow-workflow-change"}, []string{"--full", "--allow-workflow-change"}, []string{"--build-worktree", "other", "--allow-workflow-change"}}
	for _, args := range invalid {
		if rt.Try(ciOptions(args)).Err == nil {
			t.Fatal("assert failed: rt.Try(ciOptions(args)).Err == nil")
		}
	}
}
