package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_YtEnrichThumbs_YtEnrichThumbsHashesTheOrderedFileListAndOnlyPublishesTheManifest(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Clock = sys.FixedClock()
	manifest, err := ytEnrichThumbs(h, "abcdefghijk", "images")
	if err != nil {
		t.Fatal(err)
	}
	if boardDisplay(manifest, "manifest_sha256", "") != "a3ec6856c02e49b96bf28dece147b6444781287cee5da4582b33cc601f822d12" {
		t.Fatal("assert failed: boardDisplay(manifest, \"manifest_sha256\", \"\") != \"a3ec6856c02e49b96bf28dece147b6444781287cee5da4582b33cc601f822d12\"")
	}
	rows := rulesRows(manifest, "files")
	if len(rows) != 6 {
		t.Fatal("assert failed: len(rows) != 6")
	}
	if boardDisplay(rows[0], "file", "") != "abcdefghijk/hqdefault.jpg" {
		t.Fatal("assert failed: boardDisplay(rows[0], \"file\", \"\") != \"abcdefghijk/hqdefault.jpg\"")
	}
	dir := nativeJoin("images", "abcdefghijk")
	file := nativeJoin(dir, "thumbs_manifest.json")
	v, err := h.Fs.ReadText(file)
	if err != nil {
		t.Fatal(err)
	}
	if v != prettyJSON(orderedJSON(manifest)) {
		t.Fatal("assert failed: v != prettyJSON(orderedJSON(manifest))")
	}
	v2, err := h.Fs.Exists(nativeJoin(dir, "hqdefault.jpg"))
	if err != nil {
		t.Fatal(err)
	}
	if v2 {
		t.Fatal("assert failed: v2")
	}
	if rt.Try(ytEnrichThumbs(h, "abcdefghijk", " ")).Err == nil {
		t.Fatal("assert failed: rt.Try(ytEnrichThumbs(h, \"abcdefghijk\", \" \")).Err == nil")
	}
}

func Test_YtEnrichThumbs_YtEnrichLinksCountsTheRequestedFilesAndSkipsUnreadableInputs(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.WriteText("/notes.md", "Code: https://github.com/demo/example"); err != nil {
		t.Fatal(err)
	}
	result := ytEnrichLinks(h, []string{"/notes.md", "/missing.md"})
	if visualCount(result, "files_scanned") != 2 {
		t.Fatal("assert failed: visualCount(result, \"files_scanned\") != 2")
	}
	v, _ := result.Get("companion_links")
	if !rt.Equal(cockpitStrings(v, "github"), []string{"https://github.com/demo/example"}) {
		t.Fatal("assert failed: !rt.Equal(cockpitStrings(v, \"github\"), []string{\"https://github.com/demo/example\"})")
	}
}
