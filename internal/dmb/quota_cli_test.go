package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_QuotaCLI_QuotaPlanParsesAllOptionsAndRejectsInvalidCountsAndUnknownFlags(t *testing.T) {
	opts, err := parseQuotaArgs([]string{"--root", "a", "--task", "hello", "--base", "HEAD", "--mode", "feature", "--size", "S", "--outer-harness", "swarm", "--lean", "--sensitive", "--json", "--merge-gate", "--diff-lines", "+31"})
	if err != nil {
		t.Fatal(err)
	}
	if !(opts.Root == "a" && opts.Task == "hello" && rt.Equal(opts.Base, new("HEAD"))) {
		t.Fatal("assert failed: !(opts.Root == \"a\" && opts.Task == \"hello\" && rt.Equal(opts.Base, new(\"HEAD\")))")
	}
	if !(opts.Mode == "feature" && opts.Size == "S" && opts.Outer == "swarm") {
		t.Fatal("assert failed: !(opts.Mode == \"feature\" && opts.Size == \"S\" && opts.Outer == \"swarm\")")
	}
	if !(opts.Lean && opts.Sensitive && opts.AsJSON && opts.Merge && opts.Lines == 31) {
		t.Fatal("assert failed: !(opts.Lean && opts.Sensitive && opts.AsJSON && opts.Merge && opts.Lines == 31)")
	}
	invalid := [][]string{[]string{"--diff-lines", "-1"}, []string{"--task"}, []string{"--unknown"}}
	for _, args := range invalid {
		if _, err := parseQuotaArgs(args); err != nil {
			failure := err.(UsageError)
			if failure.Message == "" {
				t.Fatal("assert failed: (failure.Message == \"\")")
			}
			continue
		}
		if !false {
			t.Fatal("assert failed: !false")
		}
	}
}

func Test_QuotaCLI_QuotaPlanTextHasTheOriginalFieldOrderAndJSONIncludesDetails(t *testing.T) {
	plan := computeQuotaPlan("S", "", 0, false, "", false, false)
	if quotaOutput(plan, false) != "quota_plan [inline-zero-spawn]: max_subagents=0 review=author-inline-checklist panel_seats=0 worktrees<=1" {
		t.Fatal("assert failed: quotaOutput(plan, false) != \"quota_plan [inline-zero-spawn]: max_subagents=0 review=author-inline-checklist panel_seats=0 worktrees<=1\"")
	}
	if !strings.Contains(quotaOutput(plan, true), `"slice_worker": "flash"`) {
		t.Fatal("assert failed: !strings.Contains(quotaOutput(plan, true), `\"slice_worker\": \"flash\"`)")
	}
}

func Test_QuotaCLI_QuotaPlanExcludesDriveNetworkShareAndPOSIXRoots(t *testing.T) {
	if !quotaFilesystemRoot("C:\\", true) {
		t.Fatal("assert failed: !quotaFilesystemRoot(\"C:\\\\\", true)")
	}
	if !quotaFilesystemRoot("//host/share/", true) {
		t.Fatal("assert failed: !quotaFilesystemRoot(\"//host/share/\", true)")
	}
	if !quotaFilesystemRoot("/", false) {
		t.Fatal("assert failed: !quotaFilesystemRoot(\"/\", false)")
	}
	if quotaFilesystemRoot("C:/repo", true) {
		t.Fatal("assert failed: quotaFilesystemRoot(\"C:/repo\", true)")
	}
	if quotaFilesystemRoot("//host/share/repo", true) {
		t.Fatal("assert failed: quotaFilesystemRoot(\"//host/share/repo\", true)")
	}
	if quotaFilesystemRoot("/repo", false) {
		t.Fatal("assert failed: quotaFilesystemRoot(\"/repo\", false)")
	}
}
