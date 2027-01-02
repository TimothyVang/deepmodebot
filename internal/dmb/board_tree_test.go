package dmb

import (
	"encoding/hex"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_BoardTree_BoardDigestReadsBinaryFilesInChunksAndDistinguishesMissingAndNonfile(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	if !(boardDigest(h, "/repo") == "nonfile" && boardDigest(h, "/repo/absent") == "missing") {
		t.Fatal("assert failed: !(boardDigest(h, \"/repo\") == \"nonfile\" && boardDigest(h, \"/repo/absent\") == \"missing\")")
	}
	data := rt.Filled[byte](65537, 255)
	expected := hex.EncodeToString(rt.SHA256(data))
	if err := h.Fs.Write("/repo/data", data); err != nil {
		t.Fatal(err)
	}
	if boardDigest(h, "/repo/data") != expected {
		t.Fatal("assert failed: boardDigest(h, \"/repo/data\") != expected")
	}
}

func Test_BoardTree_BoardFingerprintPreservesGitPathBytesAndSuppressesRenameSourcesAndContainedWorktrees(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo/.worktrees/a"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/repo/.git/worktrees/a"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/.worktrees/a/.git", "gitdir: ../../.git/worktrees/a\n"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/.git/worktrees/a/HEAD", "ref"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/.git/worktrees/a/commondir", "../.."); err != nil {
		t.Fatal(err)
	}
	index := "100755 abc 0\tnew\tname\n.txt\x00100644 abc 0\t.scratch/db\x00"
	status := "R  new\tname\n.txt\x00old.txt\x00?? .worktrees/a/\x00?? nested/\x00?? new\x00"
	modes := boardModes(h, "/repo", index, status)
	if modes.Len() != 3 {
		t.Fatal("assert failed: modes.Len() != 3")
	}
	v, ok := modes.Get("new\tname\n.txt")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if v != "100755" {
		t.Fatal("assert failed: v != \"100755\"")
	}
	v2, ok2 := modes.Get("nested/")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if v2 != "" {
		t.Fatal("assert failed: v2 != \"\"")
	}
	v3, ok3 := modes.Get("new")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if v3 != "" {
		t.Fatal("assert failed: v3 != \"\"")
	}
}

func Test_BoardTree_BoardNonGitFingerprintSortsComponentsAndSkipsScratchAndBuildOutput(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Process = sys.SystemProcess()
	h.Env = sys.NewEnv()
	if err := h.Fs.MakeDirAll("/repo/a"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/repo/build"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/repo/.scratch"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/build/bin", "ignored"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/.scratch/log", "ignored"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/a.txt", "abc"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/a/b", ""); err != nil {
		t.Fatal(err)
	}
	first := hex.EncodeToString(rt.SHA256([]byte("")))
	second := hex.EncodeToString(rt.SHA256([]byte("abc")))
	v, err := realPath(h, "/repo")
	if err != nil {
		t.Fatal(err)
	}
	header := jsonx.Encode(v)
	if boardTree(h, "/repo") != hex.EncodeToString(rt.SHA256([]byte("ROOT:"+header+"\nF:a/b:"+first+"\nF:a.txt:"+second+"\n"))) {
		t.Fatal("assert failed: boardTree(h, \"/repo\") != hex.EncodeToString(rt.SHA256([]byte(\"ROOT:\" + header + \"\\nF:a/b:\" + first + \"\\nF:a.txt:\" + second + \"\\n\")))")
	}
}
