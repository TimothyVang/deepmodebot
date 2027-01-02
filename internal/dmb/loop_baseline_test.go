package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_LoopBaseline_LoopBaselineCapturesBinaryFilesAndDeletionsWithoutTouchingProtectedPaths(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo/src"); err != nil {
		t.Fatal(err)
	}
	state := LoopBaselineFields{PreUntracked: []string{}, PreOversized: []string{}}
	v, err := loopBaseRestoreBytes(h, "/repo", "src/file.bin", "00ff")
	if err != nil {
		t.Fatal(err)
	}
	if !v {
		t.Fatal("assert failed: !v")
	}
	v2, err := loopBaseRestoreBytes(h, "/repo", "src/file.bin", "00ff")
	if err != nil {
		t.Fatal(err)
	}
	if v2 {
		t.Fatal("assert failed: v2")
	}
	loopSnapshotDirty(h, "/repo", []string{"src/file.bin", "removed", ".scratch/log"}, &state)
	v3, ok := state.PreDirtyHex.Get("src/file.bin")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v3, new("00ff")) {
		t.Fatal("assert failed: !rt.Equal(v3, new(\"00ff\"))")
	}
	v4, ok2 := state.PreDirtyHex.Get("removed")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if v4 != nil {
		t.Fatal("assert failed: v4 != nil")
	}
	if state.PreDirtyHex.Len() != 2 {
		t.Fatal("assert failed: state.PreDirtyHex.Len() != 2")
	}
	if !loopBaseSkip("src/file.bin", []string{"SRC"}, state) {
		t.Fatal("assert failed: !loopBaseSkip(\"src/file.bin\", []string{\"SRC\"}, state)")
	}
	if loopBaseSkip("src2/file.bin", []string{"SRC"}, state) {
		t.Fatal("assert failed: loopBaseSkip(\"src2/file.bin\", []string{\"SRC\"}, state)")
	}
	if !loopBaseSkip(".deepmodebot/ratchet.json", []string{}, state) {
		t.Fatal("assert failed: !loopBaseSkip(\".deepmodebot/ratchet.json\", []string{}, state)")
	}
	v5, err := loopBaseRemove(h, "/repo", "src/file.bin")
	if err != nil {
		t.Fatal(err)
	}
	if !v5 {
		t.Fatal("assert failed: !v5")
	}
	if fileExists(h, "/repo/src/file.bin") {
		t.Fatal("assert failed: fileExists(h, \"/repo/src/file.bin\")")
	}
}

func Test_LoopBaseline_LoopRollbackRejectsControlPathsAndLinksBeforeAnyWrite(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/other"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/other/data", "untouched"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.Symlink("/other", "/repo/link"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.Symlink("/other/data", "/repo/file"); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"../other/data", "/other/data", "link/data", "file", "folder/../file", ".git/config", "D:/data", "a//b"} {
		if rt.Try(loopBaseRestoreBytes(h, "/repo", path, "61")).Err == nil {
			t.Fatal("assert failed: rt.Try(loopBaseRestoreBytes(h, \"/repo\", path, \"61\")).Err == nil")
		}
	}
	incomplete := LoopBaselineFields{PreUntracked: []string{}, PreOversized: []string{""}}
	if rt.TryUnit(loopBaseCheck(h, "/repo", incomplete)).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(loopBaseCheck(h, \"/repo\", incomplete)).Err == nil")
	}
	v, err := h.Fs.ReadText("/other/data")
	if err != nil {
		t.Fatal(err)
	}
	if v != "untouched" {
		t.Fatal("assert failed: v != \"untouched\"")
	}
}
