package dmb

import (
	"strconv"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_SuggestFiles_SuggestGroupsPluginAssetsAuxiliaryDocsAndRepeatedHistory(t *testing.T) {
	if suggestSubsystem("/plugins/p/assets/ui/home.css/") != "assets/ui" {
		t.Fatal("assert failed: suggestSubsystem(\"/plugins/p/assets/ui/home.css/\") != \"assets/ui\"")
	}
	if suggestSubsystem("plugins/p/assets/logo.png") != "plugins/p" {
		t.Fatal("assert failed: suggestSubsystem(\"plugins/p/assets/logo.png\") != \"plugins/p\"")
	}
	if suggestSubsystem("readme.md") != "root" {
		t.Fatal("assert failed: suggestSubsystem(\"readme.md\") != \"root\"")
	}
	if !(suggestAux("\\docs\\research") && !suggestAux("docs/researcher")) {
		t.Fatal("assert failed: !(suggestAux(\"\\\\docs\\\\research\") && !suggestAux(\"docs/researcher\"))")
	}
	if graphParent("src/lib/a") != "src/lib" {
		t.Fatal("assert failed: graphParent(\"src/lib/a\") != \"src/lib\"")
	}
	if suggestNormpath("a//.././../../b/../c") != "../../c" {
		t.Fatal("assert failed: suggestNormpath(\"a//.././../../b/../c\") != \"../../c\"")
	}
	counts := suggestCountChurn("src\\db\\x.rs\r\n\nsrc/db/x.rs\nsrc/main.rs")
	v, ok := counts.Get("src/db")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if v != 2 {
		t.Fatal("assert failed: v != 2")
	}
	v2, ok2 := counts.Get("src")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if v2 != 1 {
		t.Fatal("assert failed: v2 != 1")
	}
}

func Test_SuggestFiles_SuggestKeepsMissingGitPathsForReferenceResolutionAndDeduplicatesFiles(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo/src"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/src/a.rs", ""); err != nil {
		t.Fatal(err)
	}
	tracked := suggestDecode("src\\a.rs\x00lost/dir/file\x00node_modules/tool\x00")
	files, known := suggestCollect(h, "/repo", tracked, []string{"src/a.rs"})
	if !rt.Equal(files, []string{"src/a.rs"}) {
		t.Fatal("assert failed: !rt.Equal(files, []string{\"src/a.rs\"})")
	}
	if !(known.Has("") && known.Has("lost") && known.Has("lost/dir/file")) {
		t.Fatal("assert failed: !(known.Has(\"\") && known.Has(\"lost\") && known.Has(\"lost/dir/file\"))")
	}
	if known.Has("node_modules") {
		t.Fatal("assert failed: known.Has(\"node_modules\")")
	}
}

func Test_SuggestFiles_SuggestFallsBackToWalkingNonGitTreesWithoutScanningGeneratedFolders(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Process = sys.SystemProcess()
	if err := h.Fs.MakeDirAll("/repo/src/build"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/src/build/skip.rs", ""); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/src/core.rs", ""); err != nil {
		t.Fatal(err)
	}
	files, known := suggestFiles(h, "/repo")
	if !rt.Equal(files, []string{"src/core.rs"}) {
		t.Fatal("assert failed: !rt.Equal(files, []string{\"src/core.rs\"})")
	}
	if !(known.Has("src") && !known.Has("src/build")) {
		t.Fatal("assert failed: !(known.Has(\"src\") && !known.Has(\"src/build\"))")
	}
	if suggestChurn(h, "/repo").Len() != 0 {
		t.Fatal("assert failed: suggestChurn(h, \"/repo\").Len() != 0")
	}
}

func Test_SuggestFiles_SuggestFiltersBulkDumpsOnlyInTrackedReposAndKeepsFifteenPercentCode(t *testing.T) {
	var paths []string
	for i := range 400 {
		paths = append(paths, "raw/data/"+strconv.Itoa(i)+".txt")
		var ext string
		if i < 60 {
			ext = "RS"
		} else {
			ext = "txt"
		}
		paths = append(paths, "raw/code/"+strconv.Itoa(i)+"."+ext)
	}
	if len(suggestFilterBulk([]string{}, paths)) != 800 {
		t.Fatal("assert failed: len(suggestFilterBulk([]string{}, paths)) != 800")
	}
	kept := suggestFilterBulk([]string{"README.md"}, paths)
	if !(len(kept) == 400 && kept[0] == "raw/code/0.RS") {
		t.Fatal("assert failed: !(len(kept) == 400 && kept[0] == \"raw/code/0.RS\")")
	}
}
