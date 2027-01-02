package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_Paths_GitDiscoveryWalksFromFilesAndResolvesLinkedCheckoutsWithoutAGitProcess(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/main/.git/worktrees/feature"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/feature/src/nested"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/feature/src/nested/item", "x"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/feature/.git", "GITDIR: ../main/.git/worktrees/feature\n"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/main/.git/worktrees/feature/commondir", "../..\n"); err != nil {
		t.Fatal(err)
	}
	roots, err := projectRoots(h, "/feature/src/nested/item")
	if err != nil {
		t.Fatal(err)
	}
	if len(roots) != 2 {
		t.Fatal("assert failed: len(roots) != 2")
	}
	v, err := normCompareKey(h, roots[0])
	if err != nil {
		t.Fatal(err)
	}
	v2, err := normCompareKey(h, "/feature")
	if err != nil {
		t.Fatal(err)
	}
	if v != v2 {
		t.Fatal("assert failed: v != v2")
	}
	v3, err := normCompareKey(h, roots[1])
	if err != nil {
		t.Fatal(err)
	}
	v4, err := normCompareKey(h, "/main")
	if err != nil {
		t.Fatal(err)
	}
	if v3 != v4 {
		t.Fatal("assert failed: v3 != v4")
	}
	v5, err := projectRoots(h, "/main")
	if err != nil {
		t.Fatal(err)
	}
	if len(v5) != 1 {
		t.Fatal("assert failed: len(v5) != 1")
	}
	if err := h.Fs.WriteText("/feature/.git", "gitdir: /main/.git/worktrees/feature\n"); err != nil {
		t.Fatal(err)
	}
	v6, err := projectRoots(h, "/feature")
	if err != nil {
		t.Fatal(err)
	}
	if len(v6) != 2 {
		t.Fatal("assert failed: len(v6) != 2")
	}
}

func Test_Paths_NonRepositoriesFallBackAndSubmoduleMetadataIsNotAMainCheckout(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/app"); err != nil {
		t.Fatal(err)
	}
	v, err := gitProjectRoots(h, "/app")
	if err != nil {
		t.Fatal(err)
	}
	if v != nil {
		t.Fatal("assert failed: v != nil")
	}
	roots, err := projectRoots(h, "/app")
	if err != nil {
		t.Fatal(err)
	}
	if len(roots) != 1 {
		t.Fatal("assert failed: len(roots) != 1")
	}
	v3 := roots[0]
	v2, err := realPath(h, "/app")
	if err != nil {
		t.Fatal(err)
	}
	if v3 != v2 {
		t.Fatal("assert failed: v3 != v2")
	}
	if err := h.Fs.WriteText("/app/.git", "gitdir: /main/.git/modules/app"); err != nil {
		t.Fatal(err)
	}
	v4, err := projectRoots(h, "/app")
	if err != nil {
		t.Fatal(err)
	}
	if len(v4) != 1 {
		t.Fatal("assert failed: len(v4) != 1")
	}
	if err := h.Fs.WriteText("/app/.git", "gitdir: .git"); err != nil {
		t.Fatal(err)
	}
	v5, err := projectRoots(h, "/app")
	if err != nil {
		t.Fatal(err)
	}
	if len(v5) != 1 {
		t.Fatal("assert failed: len(v5) != 1")
	}
	v6, err := inside(h, "/app/src/missing", "/app")
	if err != nil {
		t.Fatal(err)
	}
	if !v6 {
		t.Fatal("assert failed: !v6")
	}
	v7, err := inside(h, "/app-other", "/app")
	if err != nil {
		t.Fatal(err)
	}
	if v7 {
		t.Fatal("assert failed: v7")
	}
	v8, err := inside(h, "/app/missing/../../elsewhere", "/app")
	if err != nil {
		t.Fatal(err)
	}
	if v8 {
		t.Fatal("assert failed: v8")
	}
}

func Test_Paths_PathContainmentFollowsIntermediateLinksBeforeParentTraversal(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/external/sub"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.Symlink("/external/sub", "/repo/link"); err != nil {
		t.Fatal(err)
	}
	v, err := inside(h, "/repo/link/../item", "/repo")
	if err != nil {
		t.Fatal(err)
	}
	if v {
		t.Fatal("assert failed: v")
	}
	v2, err := inside(h, "/repo/missing/../link/item", "/repo")
	if err != nil {
		t.Fatal(err)
	}
	if v2 {
		t.Fatal("assert failed: v2")
	}
}
