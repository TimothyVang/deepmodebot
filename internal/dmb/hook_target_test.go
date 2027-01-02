package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_HookTarget_TargetPushSelectionOnlyRecognizesPinnedFeatureWorktrees(t *testing.T) {
	sha := "1234567890123456789012345678901234567890"
	cmd := "git -C .worktrees/topic push --dry-run origin " + sha + ":refs/heads/"
	if !rt.Equal(hookPinnedWorktreeArgs(cmd+"feat/one"), new(rt.Tuple3[string, string, string]{A: ".worktrees/topic", B: sha, C: "feat/one"})) {
		t.Fatal("assert failed: !rt.Equal(hookPinnedWorktreeArgs(cmd + \"feat/one\"), new(rt.Tuple3[string, string, string]{A: \".worktrees/topic\", B: sha, C: \"feat/one\"}))")
	}
	if hookPinnedWorktreeArgs(cmd+"main") != nil {
		t.Fatal("assert failed: hookPinnedWorktreeArgs(cmd + \"main\") != nil")
	}
	if hookPinnedWorktreeArgs(cmd+"feat/one && pwd") != nil {
		t.Fatal("assert failed: hookPinnedWorktreeArgs(cmd + \"feat/one && pwd\") != nil")
	}
}

func Test_HookTarget_TargetMergeAcceptsAPlainQuotedWorktreeAndTheExactGitHubRepository(t *testing.T) {
	v, _ := hookMergeDir("'work tree'")
	if v != "work tree" {
		t.Fatal("assert failed: v != \"work tree\"")
	}
	v2, _ := hookMergeDir("a && b")
	if v2 != "" {
		t.Fatal("assert failed: v2 != \"\"")
	}
	if !hookMergeOrigin("git@github.com:Owner/Repo.git/", "owner/repo") {
		t.Fatal("assert failed: !hookMergeOrigin(\"git@github.com:Owner/Repo.git/\", \"owner/repo\")")
	}
	if hookMergeOrigin("https://github.com/owner/other", "owner/repo") {
		t.Fatal("assert failed: hookMergeOrigin(\"https://github.com/owner/other\", \"owner/repo\")")
	}
}

func Test_HookTarget_TargetCaptureSkipsScratchAndDeduplicatesAuthorizedEdits(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	h.Process = sys.TestProcess()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	root := wsReal(h, "/repo")
	gates := HookTargetGates{}
	if hookTargetCapture(h, &gates, nativeJoin(root, ".scratch/x"), []string{root}) == nil {
		t.Fatal("assert failed: hookTargetCapture(h, &gates, nativeJoin(root, \".scratch/x\"), []string{root}) == nil")
	}
	if len(gates.Roots) != 0 {
		t.Fatal("assert failed: len(gates.Roots) != 0")
	}
	if hookTargetCapture(h, &gates, "/outside/x", []string{root}) != nil {
		t.Fatal("assert failed: hookTargetCapture(h, &gates, \"/outside/x\", []string{root}) != nil")
	}
	for _, file := range []string{"x", "y"} {
		if hookTargetCapture(h, &gates, nativeJoin(root, file), []string{root}) == nil {
			t.Fatal("assert failed: hookTargetCapture(h, &gates, nativeJoin(root, file), []string{root}) == nil")
		}
	}
	if !rt.Equal(gates.Roots, []string{root}) {
		t.Fatal("assert failed: !rt.Equal(gates.Roots, []string{root})")
	}
	record := "worktree " + root + "\x00HEAD abc\x00branch refs/heads/topic\x00\x00"
	if !hookTargetRegistered(h, record, root, rt.Tuple2[string, string]{A: "abc", B: "topic"}) {
		t.Fatal("assert failed: !hookTargetRegistered(h, record, root, rt.Tuple2[string, string]{A: \"abc\", B: \"topic\"})")
	}
	if hookTargetRegistered(h, record, root, rt.Tuple2[string, string]{A: "abc", B: "other"}) {
		t.Fatal("assert failed: hookTargetRegistered(h, record, root, rt.Tuple2[string, string]{A: \"abc\", B: \"other\"})")
	}
	if hookTargetRegistered(h, record, root, rt.Tuple2[string, string]{A: "def", B: "topic"}) {
		t.Fatal("assert failed: hookTargetRegistered(h, record, root, rt.Tuple2[string, string]{A: \"def\", B: \"topic\"})")
	}
}
