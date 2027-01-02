package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_Sandbox_SandboxIDsRejectTraversalAndMatchStudioNames(t *testing.T) {
	v, err := sandboxName("ab12cd34-1234")
	if err != nil {
		t.Fatal(err)
	}
	if v != "th-ab12cd34" {
		t.Fatal("assert failed: v != \"th-ab12cd34\"")
	}
	v2, _ := sandboxName("../escape")
	if v2 != "" {
		t.Fatal("assert failed: v2 != \"\"")
	}
	v3, _ := sandboxName("")
	if v3 != "" {
		t.Fatal("assert failed: v3 != \"\"")
	}
}

func Test_Sandbox_SandboxDestinationsRejectLinksOutsideTheRootAndPreviousWorktrees(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/outside"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.Symlink("/outside", "/repo/link"); err != nil {
		t.Fatal(err)
	}
	v, _ := sandboxRepo(h, "/repo", "/repo/link")
	if v != "" {
		t.Fatal("assert failed: v != \"\"")
	}
	v2, _ := sandboxDestination(h, "/repo", "/repo/link/worktrees", "th-one")
	if v2 != "" {
		t.Fatal("assert failed: v2 != \"\"")
	}
	v3, err := h.Fs.Exists("/outside/worktrees")
	if err != nil {
		t.Fatal(err)
	}
	if v3 {
		t.Fatal("assert failed: v3")
	}
	target, err := sandboxDestination(h, "/repo", "/repo/worktrees", "th-one")
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll(target); err != nil {
		t.Fatal(err)
	}
	v4, _ := sandboxDestination(h, "/repo", "/repo/worktrees", "th-one")
	if v4 != "" {
		t.Fatal("assert failed: v4 != \"\"")
	}
}
