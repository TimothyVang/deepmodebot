package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_HookHoldout_HoldoutIsolationPermitsOrdinarySearchExpressionsAndBlocksPrivateOperands(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	if err := h.Fs.MakeDirAll("/project/src"); err != nil {
		t.Fatal(err)
	}
	for _, command := range []string{"rg -n -e " + hookHoldoutDir + " src", "grep --regexp=" + hookHoldoutDir + " src", "git grep " + hookHoldoutDir + " -- src", "git log --grep=" + hookHoldoutDir} {
		if hookHoldoutCommandHit(h, command, "/project", false) != nil {
			t.Fatal("assert failed: hookHoldoutCommandHit(h, command, \"/project\", false) != nil")
		}
		if !rt.Equal(hookHoldoutCommandHit(h, command, "/project", true), new(hookHoldoutDir)) {
			t.Fatal("assert failed: !rt.Equal(hookHoldoutCommandHit(h, command, \"/project\", true), new(hookHoldoutDir))")
		}
	}
	for _, command2 := range []string{"rg sample " + hookHoldoutDir, "git grep -f " + hookHoldoutDir, "git grep word -- " + hookHoldoutDir, "rg " + hookHoldoutDir + " | cat"} {
		if !rt.Equal(hookHoldoutCommandHit(h, command2, "/project", false), new(hookHoldoutDir)) {
			t.Fatal("assert failed: !rt.Equal(hookHoldoutCommandHit(h, command2, \"/project\", false), new(hookHoldoutDir))")
		}
	}
	if hookHoldoutCommandHit(h, "git status --short", "/project", true) != nil {
		t.Fatal("assert failed: hookHoldoutCommandHit(h, \"git status --short\", \"/project\", true) != nil")
	}
}

func Test_HookHoldout_HoldoutScanTracksSyntheticDirectoryChangesBroadReadersAndResolutionLimits(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	rules := holdRules()
	found := hookToSegs(h, "/work")
	if found == nil {
		found = new([]string{})
	}
	v := []string{}
	found2 := hookToSegs(h, "/demo/private")
	if found2 == nil {
		found2 = new([]string{})
	}
	v2 := [][]string{*found2}
	found3 := hookToSegs(h, "/tmp")
	if found3 == nil {
		found3 = new([]string{})
	}
	scan := HookHoldoutScan{Cwd: *found, Homes: v, Roots: v2, Tmp: [][]string{*found3}, RealBudget: 200}
	if holdScanText(h, &scan, rules, "cd /demo; cat private/data") == nil {
		t.Fatal("assert failed: holdScanText(h, &scan, rules, \"cd /demo; cat private/data\") == nil")
	}
	if holdScanText(h, &scan, rules, "cd /demo; cat public/data") != nil {
		t.Fatal("assert failed: holdScanText(h, &scan, rules, \"cd /demo; cat public/data\") != nil")
	}
	if holdScanText(h, &scan, rules, "find /demo | xargs cat") == nil {
		t.Fatal("assert failed: holdScanText(h, &scan, rules, \"find /demo | xargs cat\") == nil")
	}
	if holdScanText(h, &scan, rules, "grep -r tests /tmp") == nil {
		t.Fatal("assert failed: holdScanText(h, &scan, rules, \"grep -r tests /tmp\") == nil")
	}
	if holdScanText(h, &scan, rules, "grep -r tests /work") != nil {
		t.Fatal("assert failed: holdScanText(h, &scan, rules, \"grep -r tests /work\") != nil")
	}
	if holdScanText(h, &scan, rules, "cat /work/data") != nil {
		t.Fatal("assert failed: holdScanText(h, &scan, rules, \"cat /work/data\") != nil")
	}
	scan.RealBudget = 0
	if holdScanText(h, &scan, rules, "cat /another/file") == nil {
		t.Fatal("assert failed: holdScanText(h, &scan, rules, \"cat /another/file\") == nil")
	}
	if !scan.BudgetExhausted {
		t.Fatal("assert failed: !scan.BudgetExhausted")
	}
}

func Test_HookHoldout_HoldoutScanDistinguishesUnrelatedHistoryQueriesFromLinkedRecoveryStages(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	rules := holdRules()
	scan := HookHoldoutScan{Cwd: []string{"/", "project"}, Homes: []string{}, Roots: [][]string{}, Tmp: [][]string{}, RealBudget: 200}
	if holdScanText(h, &scan, rules, "git fsck --no-dangling") != nil {
		t.Fatal("assert failed: holdScanText(h, &scan, rules, \"git fsck --no-dangling\") != nil")
	}
	if !rt.Equal(holdScanText(h, &scan, rules, "git fsck"), new("git fsck")) {
		t.Fatal("assert failed: !rt.Equal(holdScanText(h, &scan, rules, \"git fsck\"), new(\"git fsck\"))")
	}
	if holdScanText(h, &scan, rules, "git reflog; git show") != nil {
		t.Fatal("assert failed: holdScanText(h, &scan, rules, \"git reflog; git show\") != nil")
	}
	if !rt.Equal(holdScanText(h, &scan, rules, "git reflog | git show"), new(holdGitLink)) {
		t.Fatal("assert failed: !rt.Equal(holdScanText(h, &scan, rules, \"git reflog | git show\"), new(holdGitLink))")
	}
	if !rt.Equal(holdScanText(h, &scan, rules, "git reflog; while read sample; git show"), new(holdGitLink)) {
		t.Fatal("assert failed: !rt.Equal(holdScanText(h, &scan, rules, \"git reflog; while read sample; git show\"), new(holdGitLink))")
	}
	if !rt.Equal(holdScanText(h, &scan, rules, "git log -g --stat"), new("git log reflog content")) {
		t.Fatal("assert failed: !rt.Equal(holdScanText(h, &scan, rules, \"git log -g --stat\"), new(\"git log reflog content\"))")
	}
	if holdScanText(h, &scan, rules, "git -C /project log --oneline") != nil {
		t.Fatal("assert failed: holdScanText(h, &scan, rules, \"git -C /project log --oneline\") != nil")
	}
}
