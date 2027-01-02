package dmb

import (
	"testing"
)

func Test_HookGit_GitBranchScopeDropsClosedSubshellsAndPreservesOpenGroups(t *testing.T) {
	if hookWithoutSubshells("cd a; (cd b; (cd c)); (cd d") != "cd a; ; (cd d" {
		t.Fatal("assert failed: hookWithoutSubshells(\"cd a; (cd b; (cd c)); (cd d\") != \"cd a; ; (cd d\"")
	}
	if hookWithoutSubshells("cd '(work)'") != "cd '(work)'" {
		t.Fatal("assert failed: hookWithoutSubshells(\"cd '(work)'\") != \"cd '(work)'\"")
	}
	if hookCommandContext([]string{"build && cd tmp"}, "git") != "git" {
		t.Fatal("assert failed: hookCommandContext([]string{\"build && cd tmp\"}, \"git\") != \"git\"")
	}
	if hookCommandContext([]string{"cd tmp"}, "git") != "cd tmp\ngit" {
		t.Fatal("assert failed: hookCommandContext([]string{\"cd tmp\"}, \"git\") != \"cd tmp\\ngit\"")
	}
}
