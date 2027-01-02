package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_Whitelabel_WhitelabelApplyResetsDryRunAndCheckWithoutEnablingMedia(t *testing.T) {
	found := brandOptions([]string{"--dry-run", "--check", "--no-media", "--apply"})
	if found == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	opts := *found
	if !(!opts.Check && !opts.Dry && !opts.Media) {
		t.Fatal("assert failed: !(!opts.Check && !opts.Dry && !opts.Media)")
	}
}

func Test_Whitelabel_WhitelabelRebuildOnlyClearsMarkedOutputAndPreservesGitMetadata(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo/src"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/copy/.git"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/copy/brand"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/copy/.git/HEAD", "main"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/copy/keep.txt", "original"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/copy/brand/.whitelabel-build", "other"); err != nil {
		t.Fatal(err)
	}
	if rt.TryUnit(brandPrepare(h, "/repo/src", "/repo")).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(brandPrepare(h, \"/repo/src\", \"/repo\")).Err == nil")
	}
	if rt.TryUnit(brandPrepare(h, "/", "/repo")).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(brandPrepare(h, \"/\", \"/repo\")).Err == nil")
	}
	if rt.TryUnit(brandPrepare(h, "/copy", "/repo")).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(brandPrepare(h, \"/copy\", \"/repo\")).Err == nil")
	}
	v, err := devRead(h, "/copy/keep.txt")
	if err != nil {
		t.Fatal(err)
	}
	if v != "original" {
		t.Fatal("assert failed: v != \"original\"")
	}
	if err := h.Fs.WriteText("/copy/brand/.whitelabel-build", brandMarkText); err != nil {
		t.Fatal(err)
	}
	if err := brandPrepare(h, "/copy", "/repo"); err != nil {
		t.Fatal(err)
	}
	if fileExists(h, "/copy/keep.txt") {
		t.Fatal("assert failed: fileExists(h, \"/copy/keep.txt\")")
	}
	v2, err := devRead(h, "/copy/.git/HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "main" {
		t.Fatal("assert failed: v2 != \"main\"")
	}
	v3, err := devRead(h, "/copy/brand/.whitelabel-build")
	if err != nil {
		t.Fatal(err)
	}
	if v3 != brandMarkText {
		t.Fatal("assert failed: v3 != brandMarkText")
	}
}
