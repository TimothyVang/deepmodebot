package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func wfSampleSnapshot() WfDriftSnapshot {
	return WfDriftSnapshot{
		Repository:   wfPluginRepo,
		Commit:       "first",
		TreeSha:      "a",
		Prefix:       wfPlugin + "/",
		ObservedDate: "2026-01-01",
		SourceURL:    "example",
		Truncated:    false,
		Files:        []WfDriftFile{WfDriftFile{Path: "skills/tool/SKILL.md", Size: 12, Sha: "old"}, WfDriftFile{Path: "agents/editor.md", Size: 3, Sha: "removed"}, WfDriftFile{Path: "notes.txt", Size: 5, Sha: "ignored"}},
	}
}

func Test_WorkflowDriftTests_WorkflowDriftDistinguishesInventoryEditsFromUnrelatedTreeChanges(t *testing.T) {
	old := wfSampleSnapshot()
	live := wfSampleSnapshot()
	live.Commit = "second"
	live.TreeSha = "b"
	live.Files[2].Sha = "other"
	same, err := wfCompareSnapshots(old, live)
	if err != nil {
		t.Fatal(err)
	}
	v, ok := same.Get("tree_changed")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v.AsBool(), new(true)) {
		t.Fatal("assert failed: !rt.Equal(v.AsBool(), new(true))")
	}
	v2, ok2 := same.Get("inventory_drift")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v2.AsBool(), new(false)) {
		t.Fatal("assert failed: !rt.Equal(v2.AsBool(), new(false))")
	}
	live.Files[0].Sha = "modified"
	live.Files[1].Path = wfMode + "/worker.md"
	drift, err := wfCompareSnapshots(old, live)
	if err != nil {
		t.Fatal(err)
	}
	if wfDriftLine(wfPlugin, drift, true) != wfPlugin+": DRIFT (pinned=first, live=second, +1/-1/~1)\n" {
		t.Fatal("assert failed: wfDriftLine(wfPlugin, drift, true) != wfPlugin + \": DRIFT (pinned=first, live=second, +1/-1/~1)\\n\"")
	}
	if !rt.Equal(cockpitStrings(drift, "removed_workflows"), []string{"agents/editor.md"}) {
		t.Fatal("assert failed: !rt.Equal(cockpitStrings(drift, \"removed_workflows\"), []string{\"agents/editor.md\"})")
	}
	live.Files[1].Path = "skills/tool/SKILL.md"
	if rt.Try(wfCompareSnapshots(old, live)).Err == nil {
		t.Fatal("assert failed: rt.Try(wfCompareSnapshots(old, live)).Err == nil")
	}
	live.Truncated = true
	if rt.Try(wfDriftInventory(live, false)).Err == nil {
		t.Fatal("assert failed: rt.Try(wfDriftInventory(live, false)).Err == nil")
	}
}

func Test_WorkflowDriftTests_WorkflowTreesRequireLowercaseObjectIDsCompletedSubtreesAndSortedBlobPaths(t *testing.T) {
	tree, err := jsonx.Parse(`{"tree":[{"type":"blob","path":"z","sha":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},{"type":"tree","path":"sub"},{"type":"blob","path":"a","size":4,"sha":"dddddddddddddddddddddddddddddddddddddddd"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	files, err := wfTreeFiles(tree)
	if err != nil {
		t.Fatal(err)
	}
	if !(len(files) == 2 && files[0].Path == "a" && files[0].Size == 4 && files[1].Size == 0) {
		t.Fatal("assert failed: !(len(files) == 2 && files[0].Path == \"a\" && files[0].Size == 4 && files[1].Size == 0)")
	}
	if rt.Try(wfSubtree(tree, "demo/repo", "commit", "sub")).Err == nil {
		t.Fatal("assert failed: rt.Try(wfSubtree(tree, \"demo/repo\", \"commit\", \"sub\")).Err == nil")
	}
	bad, err := jsonx.Parse(`{"sha":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"}`)
	if err != nil {
		t.Fatal(err)
	}
	if rt.Try(wfGhOid(bad)).Err == nil {
		t.Fatal("assert failed: rt.Try(wfGhOid(bad)).Err == nil")
	}
}

func Test_WorkflowDriftTests_WorkflowMatrixRefreshPreservesMappingsBlocksNewRoutesAndProtectsSourceIdentity(t *testing.T) {
	matrix, err := jsonx.Parse(rt.Replace(`{"entries":[{"id":"SOURCE:agents/editor.md","name":"local"},{"id":"gone"}]}`, "SOURCE", wfPlugin))
	if err != nil {
		t.Fatal(err)
	}
	source := wfSampleSnapshot()
	source.Files = append(source.Files, WfDriftFile{Path: "automations/benny/README.md", Size: 9, Sha: "new"})
	var snapshots rt.Map[string, WfDriftSnapshot]
	snapshots.Insert(wfPlugin, source)
	overrides, err := jsonx.Parse(rt.Replace(`{"SOURCE:agents/editor.md":{"state":"ready"}}`, "SOURCE", wfPlugin))
	if err != nil {
		t.Fatal(err)
	}
	updated, count, err := wfRefreshMatrix(matrix, snapshots, overrides)
	if err != nil {
		t.Fatal(err)
	}
	rows := rulesRows(updated, "entries")
	if !(count == 3 && rt.Equal(hookString(rows[0], "name"), new("local")) && rt.Equal(hookString(rows[0], "state"), new("ready"))) {
		t.Fatal("assert failed: !(count == 3 && rt.Equal(hookString(rows[0], \"name\"), new(\"local\")) && rt.Equal(hookString(rows[0], \"state\"), new(\"ready\")))")
	}
	if !rt.Equal(hookString(rows[1], "disposition"), new("not-applicable")) {
		t.Fatal("assert failed: !rt.Equal(hookString(rows[1], \"disposition\"), new(\"not-applicable\"))")
	}
	if !(rt.Equal(hookString(rows[2], "name"), new("tool")) && rt.Equal(hookString(rows[2], "state"), new("blocked"))) {
		t.Fatal("assert failed: !(rt.Equal(hookString(rows[2], \"name\"), new(\"tool\")) && rt.Equal(hookString(rows[2], \"state\"), new(\"blocked\")))")
	}
	bad, err := jsonx.Parse(rt.Replace(`{"SOURCE:agents/editor.md":{"commit":"edited"}}`, "SOURCE", wfPlugin))
	if err != nil {
		t.Fatal(err)
	}
	if rt.Try2(wfRefreshMatrix(matrix, snapshots, bad)).Err == nil {
		t.Fatal("assert failed: rt.Try2(wfRefreshMatrix(matrix, snapshots, bad)).Err == nil")
	}
}

func Test_WorkflowDriftTests_WorkflowRefreshPreviewPublishesGroupedEvidenceAndRefusesReuse(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/root/staging"); err != nil {
		t.Fatal(err)
	}
	outputs := []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: "sources/sample.json", B: "one"}, rt.Tuple2[string, string]{A: "matrix.json", B: "two"}}
	if err := wfPreviewFiles(h, "/root/staging", "/root/preview", outputs); err != nil {
		t.Fatal(err)
	}
	v, err := h.Fs.ReadText("/root/preview/sources/sample.json")
	if err != nil {
		t.Fatal(err)
	}
	if v != "one" {
		t.Fatal("assert failed: v != \"one\"")
	}
	v2, err := h.Fs.ReadText("/root/preview/matrix.json")
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "two" {
		t.Fatal("assert failed: v2 != \"two\"")
	}
	if rt.TryUnit(wfNewPreview(h, "/root/preview")).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(wfNewPreview(h, \"/root/preview\")).Err == nil")
	}
}
