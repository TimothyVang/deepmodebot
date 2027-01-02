package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_HookGitBranch_GitBranchGuardResolvesMultilineDirectoryChangesAndExplicitRepositoryOverrides(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	root := wsAbsolute(h, ".")
	before := "cd -P 'work tree'\ncd nested && export GIT_DIR=../meta "
	matched := "git -C ../other -C child --git-dir=\".git data\" push"
	found := hookGitTarget(h, before, matched, root)
	if found == nil {
		found = new(HookGitTarget{Cwd: ""})
	}
	target := *found
	if target.Cwd != wsAbsolute(h, "work tree/other/child") {
		t.Fatal("assert failed: target.Cwd != wsAbsolute(h, \"work tree/other/child\")")
	}
	if target.GitDir != wsAbsolute(h, "work tree/other/child/.git data") {
		t.Fatal("assert failed: target.GitDir != wsAbsolute(h, \"work tree/other/child/.git data\")")
	}
	found2 := hookGitTarget(h, before, "git -C repo push", root)
	if found2 == nil {
		found2 = new(HookGitTarget{Cwd: ""})
	}
	env := *found2
	if env.Cwd != wsAbsolute(h, "work tree/nested/repo") {
		t.Fatal("assert failed: env.Cwd != wsAbsolute(h, \"work tree/nested/repo\")")
	}
	if env.GitDir != wsAbsolute(h, "work tree/meta") {
		t.Fatal("assert failed: env.GitDir != wsAbsolute(h, \"work tree/meta\")")
	}
	if hookGitTarget(h, "cd $WORK\n", "git push", root) != nil {
		t.Fatal("assert failed: hookGitTarget(h, \"cd $WORK\\n\", \"git push\", root) != nil")
	}
	if hookGitTarget(h, "GIT_DIR=%DIR% ", "git push", root) != nil {
		t.Fatalf("%s", "assert failed: hookGitTarget(h, \"GIT_DIR=%DIR% \", \"git push\", root) != nil")
	}
	if hookGitTarget(h, "", "git -C `pwd` push", root) != nil {
		t.Fatal("assert failed: hookGitTarget(h, \"\", \"git -C `pwd` push\", root) != nil")
	}
}

func Test_HookGitBranch_GitBranchGuardTreatsUnknownTargetsConservativelyAndCachesDetachedHeadsSeparately(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	h.Process = sys.TestProcess()
	cwd := wsAbsolute(h, ".")
	if err := h.Fs.MakeDirAll(cwd); err != nil {
		t.Fatal(err)
	}
	key := hookGitKey(HookGitTarget{Cwd: cwd})
	var cache rt.Map[string, string]
	pattern := compileRule("^(main|master|trunk)$")
	for _, item := range []rt.Tuple2[string, bool]{rt.Tuple2[string, bool]{A: "main", B: true}, rt.Tuple2[string, bool]{A: "feature/main", B: false}, rt.Tuple2[string, bool]{A: "", B: false}} {
		cache.Insert(key, item.A)
		if hookBranchRuleApplies(h, new(rt.Clone(pattern)), "", "git push", cwd, &cache) != item.B {
			t.Fatal("assert failed: hookBranchRuleApplies(h, new(rt.Clone(pattern)), \"\", \"git push\", cwd, &cache) != item.B")
		}
	}
	if !hookBranchRuleApplies(h, new(rt.Clone(pattern)), "cd missing && ", "git push", cwd, &cache) {
		t.Fatal("assert failed: !hookBranchRuleApplies(h, new(rt.Clone(pattern)), \"cd missing && \", \"git push\", cwd, &cache)")
	}
	if !hookBranchRuleApplies(h, new(pattern), "", "git -C $ROOT push", cwd, &cache) {
		t.Fatal("assert failed: !hookBranchRuleApplies(h, new(pattern), \"\", \"git -C $ROOT push\", cwd, &cache)")
	}
	if cache.Len() != 1 {
		t.Fatal("assert failed: cache.Len() != 1")
	}
}

func Test_HookGitBranch_GitBranchGuardAcceptsOnlyLiteralLocalDeletionTargets(t *testing.T) {
	if !rt.Equal(hookBranchDeleteNames("git branch -qD topic/a topic_b.2 && other"), []string{"topic/a", "topic_b.2"}) {
		t.Fatal("assert failed: !rt.Equal(hookBranchDeleteNames(\"git branch -qD topic/a topic_b.2 && other\"), []string{\"topic/a\", \"topic_b.2\"})")
	}
	if !rt.Equal(hookBranchDeleteNames("git branch --delete --force feat>log"), []string{"feat"}) {
		t.Fatal("assert failed: !rt.Equal(hookBranchDeleteNames(\"git branch --delete --force feat>log\"), []string{\"feat\"})")
	}
	for _, arg := range []string{"main", "trunk", "master", "HEAD", "-r test", "--remote x", "a..b", "foo/", "-", "-a b", "--", "'topic'", "$VAR", "a*", "--track", "/absolute", ".root"} {
		if len(hookBranchDeleteNames("git branch -D okay "+arg)) != 0 {
			t.Fatal("assert failed: len(hookBranchDeleteNames(\"git branch -D okay \" + arg)) != 0")
		}
	}
	if len(hookBranchDeleteNames("git branch -D")) != 0 {
		t.Fatal("assert failed: len(hookBranchDeleteNames(\"git branch -D\")) != 0")
	}
}

func Test_HookGitBranch_GitBranchGuardPermitsSquashMergesOnlyWhenEveryChangedPathIsAccountedFor(t *testing.T) {
	changed := "src/a b\x00line\nbreak\x00"
	if !hookChangesAbsorbed(changed, "README\x00src/a\x00") {
		t.Fatal("assert failed: !hookChangesAbsorbed(changed, \"README\\x00src/a\\x00\")")
	}
	if hookChangesAbsorbed(changed, "line\nbreak\x00") {
		t.Fatal("assert failed: hookChangesAbsorbed(changed, \"line\\nbreak\\x00\")")
	}
	if hookChangesAbsorbed(changed, "README\x00src/a b\x00") {
		t.Fatal("assert failed: hookChangesAbsorbed(changed, \"README\\x00src/a b\\x00\")")
	}
	if !hookChangesAbsorbed("", "README\x00") {
		t.Fatal("assert failed: !hookChangesAbsorbed(\"\", \"README\\x00\")")
	}
}
