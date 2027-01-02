package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_InstallTree_InstallerComparesBinaryFilesPrunesStaleEntriesAndRetainsDependencies(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/src/sub"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/dst/sub"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/dst/node_modules/pkg"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/dst/obsolete/nested"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.Write("/src/sub/a", []byte{0, 255, 1}); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.Write("/dst/sub/a", []byte{0, 255, 2}); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/src/test_sample.py", "skip"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/dst/bun.lock", "stale"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/dst/node_modules/pkg/tool", "keep"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/dst/obsolete/nested/file", "remove"); err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(installTreeDiffs(h, "/src", "/missing", 1), []string{"<not installed>"}) {
		t.Fatal("assert failed: !rt.Equal(installTreeDiffs(h, \"/src\", \"/missing\", 1), []string{\"<not installed>\"})")
	}
	if !rt.Equal(installTreeDiffs(h, "/src", "/dst", 5), []string{"obsolete/nested/file", "sub/a"}) {
		t.Fatal("assert failed: !rt.Equal(installTreeDiffs(h, \"/src\", \"/dst\", 5), []string{\"obsolete/nested/file\", \"sub/a\"})")
	}
	if err := installMirror(h, "/src", "/dst"); err != nil {
		t.Fatal(err)
	}
	if len(installTreeDiffs(h, "/src", "/dst", 5)) != 0 {
		t.Fatal("assert failed: len(installTreeDiffs(h, \"/src\", \"/dst\", 5)) != 0")
	}
	v, err := h.Fs.Exists("/dst/bun.lock")
	if err != nil {
		t.Fatal(err)
	}
	if v {
		t.Fatal("assert failed: v")
	}
	v2, err := h.Fs.Exists("/dst/obsolete")
	if err != nil {
		t.Fatal(err)
	}
	if v2 {
		t.Fatal("assert failed: v2")
	}
	v3, err := h.Fs.Exists("/dst/test_sample.py")
	if err != nil {
		t.Fatal(err)
	}
	if v3 {
		t.Fatal("assert failed: v3")
	}
	v4, err := h.Fs.ReadText("/dst/node_modules/pkg/tool")
	if err != nil {
		t.Fatal(err)
	}
	if v4 != "keep" {
		t.Fatal("assert failed: v4 != \"keep\"")
	}
}

func Test_InstallTree_InstallerComparesTheTailAfterAFull64KiBChunk(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	bytesValue := rt.Filled[byte](65537, 42)
	if err := h.Fs.Write("/a", bytesValue); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.Write("/b", bytesValue); err != nil {
		t.Fatal(err)
	}
	if !installEqual(h, "/a", "/b") {
		t.Fatal("assert failed: !installEqual(h, \"/a\", \"/b\")")
	}
	bytesValue[65536] = 41
	if err := h.Fs.Write("/b", bytesValue); err != nil {
		t.Fatal(err)
	}
	if installEqual(h, "/a", "/b") {
		t.Fatal("assert failed: installEqual(h, \"/a\", \"/b\")")
	}
}

func Test_InstallTree_InstallerNeverWritesThroughANestedLinkOrPrunesOnMissingSource(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/src/sub"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/dst"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/outside"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/outside/file", "original"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/src/sub/file", "replacement"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.Symlink("/outside", "/dst/sub"); err != nil {
		t.Fatal(err)
	}
	if rt.TryUnit(installMirror(h, "/src", "/dst")).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(installMirror(h, \"/src\", \"/dst\")).Err == nil")
	}
	if rt.TryUnit(installMirror(h, "/missing", "/outside")).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(installMirror(h, \"/missing\", \"/outside\")).Err == nil")
	}
	v, err := h.Fs.ReadText("/outside/file")
	if err != nil {
		t.Fatal(err)
	}
	if v != "original" {
		t.Fatal("assert failed: v != \"original\"")
	}
}
