package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_GateCleanup_CleanupSizesCacheDirectoriesOnceAndSkipsLinksAndEnvironments(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo/src/__pycache__"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/repo/venv"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/venv/module.pyc", "skip"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/src/__pycache__/a.pyc", "1234"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.Symlink("/repo/venv/module.pyc", "/repo/link.pyc"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.Symlink("/repo/venv", "/repo/src/__pycache__/link"); err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(cachePaths(h, "/repo"), []string{"src/__pycache__"}) {
		t.Fatal("assert failed: !rt.Equal(cachePaths(h, \"/repo\"), []string{\"src/__pycache__\"})")
	}
	if cacheSize(h, "/repo", "src/__pycache__").Bytes != 4 {
		t.Fatal("assert failed: cacheSize(h, \"/repo\", \"src/__pycache__\").Bytes != 4")
	}
	if !(cacheKb(128) == "0.12" && cacheKb(384) == "0.38" && cacheKb(1024) == "1.00") {
		t.Fatal("assert failed: !(cacheKb(128) == \"0.12\" && cacheKb(384) == \"0.38\" && cacheKb(1024) == \"1.00\")")
	}
}
