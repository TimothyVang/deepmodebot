package dmb

import (
	"encoding/hex"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_ReplayStage_ReplayFileBindingsSortKeysAndEscapeUnicodeAndDEL(t *testing.T) {
	var files rt.Map[string, string]
	files.Insert("é", "hash")
	files.Insert("a\x7f", "a")
	expected := `{"a\u007f":"a","\u00e9":"hash"}`
	if replayFilesDigest(files) != hex.EncodeToString(rt.SHA256([]byte(expected))) {
		t.Fatal("assert failed: replayFilesDigest(files) != hex.EncodeToString(rt.SHA256([]byte(expected)))")
	}
}

func Test_ReplayStage_ReplayCandidateStagingBindsRawBytesAndFiltersNestedRuntimeDirectories(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	root := "/repo"
	source := nativeJoin(root, "source")
	parent := ".scratch/tmp/replay-fixture_0"
	target := parent + "/candidate"
	if err := h.Fs.MakeDirAll(nativeJoin(source, "src/node_modules")); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll(nativeJoin(root, parent)); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(nativeJoin(source, "src/node_modules/dep"), "dependency"); err != nil {
		t.Fatal(err)
	}
	data := rt.Filled[byte](65537, 255)
	hash := hex.EncodeToString(rt.SHA256(data))
	file := nativeJoin(source, "src/test.bin")
	if err := h.Fs.Write(file, data); err != nil {
		t.Fatal(err)
	}
	files, err := replayCopySnapshot(h, source, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if files.Len() != 1 {
		t.Fatal("assert failed: files.Len() != 1")
	}
	v, ok := files.Get("src/test.bin")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if v != hash {
		t.Fatal("assert failed: v != hash")
	}
	packet, err := replayInventory(h, root, []string{"source", "candidate", "source", "oracle"})
	if err != nil {
		t.Fatal(err)
	}
	rows, err := impactSummaryArray(packet, "expected inventories")
	if err != nil {
		t.Fatal(err)
	}
	if !(len(rows) == 2 && len(ompKeys(rows[0])) == 1 && len(ompKeys(rows[1])) == 2) {
		t.Fatal("assert failed: !(len(rows) == 2 && len(ompKeys(rows[0])) == 1 && len(ompKeys(rows[1])) == 2)")
	}
	expected := replayFilesDigest(files)
	if err := h.Fs.WriteText(file, "changed"); err != nil {
		t.Fatal(err)
	}
	result := rt.Try(replayStage(h, root, []string{"source", target, "candidate", expected}))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok2 := result.Err.(UsageError)
	if !(ok2 && failure.Message == "replay source bytes differ from the binding") {
		t.Fatal("assert failed: !(ok2 && failure.Message == \"replay source bytes differ from the binding\")")
	}
	if wsIsDir(h, nativeJoin(root, target)) {
		t.Fatal("assert failed: wsIsDir(h, nativeJoin(root, target))")
	}
	if err := h.Fs.Write(file, data); err != nil {
		t.Fatal(err)
	}
	staged, err := replayStage(h, root, []string{"source", target, "candidate", expected})
	if err != nil {
		t.Fatal(err)
	}
	if boardDisplay(staged, "src/test.bin", "") != hash {
		t.Fatal("assert failed: boardDisplay(staged, \"src/test.bin\", \"\") != hash")
	}
	dir, err := replayStagedDirectory(h, root, target)
	if err != nil {
		t.Fatal(err)
	}
	if boardDigest(h, nativeJoin(dir, "src/test.bin")) != hash {
		t.Fatal("assert failed: boardDigest(h, nativeJoin(dir, \"src/test.bin\")) != hash")
	}
	if wsIsDir(h, nativeJoin(dir, "src/node_modules")) {
		t.Fatal("assert failed: wsIsDir(h, nativeJoin(dir, \"src/node_modules\"))")
	}
	if err := replayValidateMountTree(h, dir, true); err != nil {
		t.Fatal(err)
	}
	if err := replayValidateMountTree(h, source, false); err != nil {
		t.Fatal(err)
	}
	if rt.TryUnit(replayValidateMountTree(h, source, true)).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(replayValidateMountTree(h, source, true)).Err == nil")
	}
}

func Test_ReplayStage_ReplayRejectsOverlappingDirectoriesAndMetadataLinksEvenWhenFiltering(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	root := "/repo"
	source := nativeJoin(root, "project")
	if err := h.Fs.MakeDirAll(source); err != nil {
		t.Fatal(err)
	}
	result := rt.Try(replayStageSnapshot(h, source, nativeJoin(source, "out"), true, nil))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "expected separate replay source and staging directories") {
		t.Fatal("assert failed: !(ok && failure.Message == \"expected separate replay source and staging directories\")")
	}
	for _, target := range []string{".scratch/tmp/replay-/candidate", ".scratch/tmp/replay-../candidate", ".scratch/tmp/replay-a/b/candidate", ".scratch/tmp/replay-x/base"} {
		if rt.Try(replayStagedDirectory(h, root, target)).Err == nil {
			t.Fatal("assert failed: rt.Try(replayStagedDirectory(h, root, target)).Err == nil")
		}
	}
	link := nativeJoin(source, ".git")
	if err := h.Fs.Symlink("/outside", link); err != nil {
		t.Fatal(err)
	}
	if rt.Try(replayCopySnapshot(h, source, nil, true)).Err == nil {
		t.Fatal("assert failed: rt.Try(replayCopySnapshot(h, source, nil, true)).Err == nil")
	}
	if rt.TryUnit(replayValidateMountTree(h, source, false)).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(replayValidateMountTree(h, source, false)).Err == nil")
	}
	result2 := rt.Try(replayInventory(h, root, []string{"project", "invalid"}))
	if result2.Err == nil {
		t.Fatal("assert failed: result2.Err == nil")
	}
	failure2, ok2 := result2.Err.(UsageError)
	if !(ok2 && failure2.Message == "expected candidate or oracle") {
		t.Fatal("assert failed: !(ok2 && failure2.Message == \"expected candidate or oracle\")")
	}
}

func Test_ReplayStage_ReplayValidatesAllFrozenSpecPathsBeforeReplacingAnyFile(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Clock = sys.FixedClock()
	project := "/project"
	if err := h.Fs.MakeDirAll(project); err != nil {
		t.Fatal(err)
	}
	path := nativeJoin(project, "a.js")
	if err := h.Fs.WriteText(path, "unchanged"); err != nil {
		t.Fatal(err)
	}
	var specs rt.Map[string, string]
	specs.Insert("a.js", "updated\n")
	for _, name := range []string{"z/../bad", "z//bad", "z/.git/config", "z/.acceptance/x", "z/bad:stream"} {
		specs.Insert(name, "forbidden")
		if rt.TryUnit(replayRestoreSpecs(h, project, specs)).Err == nil {
			t.Fatal("assert failed: rt.TryUnit(replayRestoreSpecs(h, project, specs)).Err == nil")
		}
		v, err := h.Fs.ReadText(path)
		if err != nil {
			t.Fatal(err)
		}
		if v != "unchanged" {
			t.Fatal("assert failed: v != \"unchanged\"")
		}
		specs.Remove(name)
	}
	specs.Insert("tests/check.js", "new")
	if err := replayRestoreSpecs(h, project, specs); err != nil {
		t.Fatal(err)
	}
	v, err := h.Fs.ReadText(path)
	if err != nil {
		t.Fatal(err)
	}
	if v != workflowLocalText("updated\n") {
		t.Fatal("assert failed: v != workflowLocalText(\"updated\\n\")")
	}
	v2, err := h.Fs.ReadText(nativeJoin(project, "tests/check.js"))
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "new" {
		t.Fatal("assert failed: v2 != \"new\"")
	}
}
