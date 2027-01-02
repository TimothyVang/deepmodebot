package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_SourceCache_CachePublicationRejectsLinksAndUnrelatedFilesWithoutReplacingThem(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/cache"); err != nil {
		t.Fatal(err)
	}
	path, err := cacheCandidate(h, "/cache")
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(path, "keep"); err != nil {
		t.Fatal(err)
	}
	if rt.Try(cachePublish(h, "/stage", "/cache")).Err == nil {
		t.Fatal("assert failed: rt.Try(cachePublish(h, \"/stage\", \"/cache\")).Err == nil")
	}
	v, err := h.Fs.ReadText(path)
	if err != nil {
		t.Fatal(err)
	}
	if v != "keep" {
		t.Fatal("assert failed: v != \"keep\"")
	}
	if err := h.Fs.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/real", "deepmodebot-runtime:go"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.Symlink("/real", path); err != nil {
		t.Fatal(err)
	}
	if rt.Try(cacheCandidate(h, "/cache")).Err == nil {
		t.Fatal("assert failed: rt.Try(cacheCandidate(h, \"/cache\")).Err == nil")
	}
	v2, err := h.Fs.ReadText("/real")
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "deepmodebot-runtime:go" {
		t.Fatal("assert failed: v2 != \"deepmodebot-runtime:go\"")
	}
}
