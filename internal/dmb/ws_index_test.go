package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_WsIndex_WorkspaceIndexParsesDirtyPathsAndResolvesMergeStagesInGitOrder(t *testing.T) {
	rows := wsBlobs("100644 aa 1\tone.rs\x00100644 bb 0\ttwo\ttest.py\x00100644 cc 3\tone.rs\x00", "two\ttest.py\x00")
	if !(len(rows) == 2 && rows[0].A == "one.rs" && rows[0].B == "cc") {
		t.Fatal("assert failed: !(len(rows) == 2 && rows[0].A == \"one.rs\" && rows[0].B == \"cc\")")
	}
	if !(rows[1].A == "two\ttest.py" && rows[1].B == "") {
		t.Fatal("assert failed: !(rows[1].A == \"two\\ttest.py\" && rows[1].B == \"\")")
	}
	if !(wsSkip("././Src\\NODE_MODULES\\x.js") && wsSkip("data.WEBP") && wsSkip("Cargo.lock")) {
		t.Fatal("assert failed: !(wsSkip(\"././Src\\\\NODE_MODULES\\\\x.js\") && wsSkip(\"data.WEBP\") && wsSkip(\"Cargo.lock\"))")
	}
	if !(!wsSkip("node_modules.txt") && !wsSkip("lib.rs")) {
		t.Fatal("assert failed: !(!wsSkip(\"node_modules.txt\") && !wsSkip(\"lib.rs\"))")
	}
	if wsRole("a/verify-local/SKILL.md") != "verify-skill" {
		t.Fatal("assert failed: wsRole(\"a/verify-local/SKILL.md\") != \"verify-skill\"")
	}
	if !(wsRole("tests/main.rs") == "test" && wsRole("pkg/main.rs") == "entrypoint") {
		t.Fatal("assert failed: !(wsRole(\"tests/main.rs\") == \"test\" && wsRole(\"pkg/main.rs\") == \"entrypoint\")")
	}
	if !(wsRole("native/blood/main.blood") == "entrypoint" && wsRole("package.blood") == "entrypoint") {
		t.Fatal("assert failed: !(wsRole(\"native/blood/main.blood\") == \"entrypoint\" && wsRole(\"package.blood\") == \"entrypoint\")")
	}
	if !(wsRole("native/blood/arena_tests.blood") == "test" && wsRole("lib/parse_test.blood") == "test") {
		t.Fatal("assert failed: !(wsRole(\"native/blood/arena_tests.blood\") == \"test\" && wsRole(\"lib/parse_test.blood\") == \"test\")")
	}
	if !(wsRole("native/blood/symbols.blood") == "source" && intelLang("src/Task.BLOOD") == "blood") {
		t.Fatal("assert failed: !(wsRole(\"native/blood/symbols.blood\") == \"source\" && intelLang(\"src/Task.BLOOD\") == \"blood\")")
	}
}

func Test_WsIndex_WorkspaceIndexShadowsBaselineFilesHidesDeletionsAndRemovesRevertedOverlays(t *testing.T) {
	h := &Host{}
	h.Clock = sys.FixedClock()
	h.Fs = sys.NewMemFs()
	db, err := wsOpen(h, ":memory:", false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		SqliteClose(db)
	}()
	repo := WsRepo{RepoKey: "main", WorktreeKey: "main"}
	if err := wsUpsertRepo(h, db, repo, true); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/a.rs", "pub fn original() {}"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/b.rs", "pub fn removed() {}"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/c.rs", "pub fn shared() {}"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/raw", "abc\x00def"); err != nil {
		t.Fatal(err)
	}
	var empty rt.Map[string, WsStamp]
	seed := wsScanIndex(h, "/repo", "", []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: "a.rs", B: "a"}, rt.Tuple2[string, string]{A: "b.rs", B: "b"}, rt.Tuple2[string, string]{A: "c.rs", B: "c"}, rt.Tuple2[string, string]{A: "raw", B: "r"}}, empty, empty)
	first, err := wsApplyIndex(db, repo, seed)
	if err != nil {
		t.Fatal(err)
	}
	if !(first.FilesIndexed == 3 && first.FilesFiltered == 1 && first.TotalSymbols == 3) {
		t.Fatal("assert failed: !(first.FilesIndexed == 3 && first.FilesFiltered == 1 && first.TotalSymbols == 3)")
	}
	base, err := wsExisting(db, "main", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/a.rs", "// no symbols"); err != nil {
		t.Fatal(err)
	}
	feature := WsRepo{RepoKey: "main", WorktreeKey: "feature"}
	delta := wsScanIndex(h, "/repo", "feature", []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: "a.rs", B: ""}, rt.Tuple2[string, string]{A: "c.rs", B: "c"}}, base, empty)
	changed, err := wsApplyIndex(db, feature, delta)
	if err != nil {
		t.Fatal(err)
	}
	if !(changed.FilesIndexed == 1 && changed.FilesSkipped == 1) {
		t.Fatal("assert failed: !(changed.FilesIndexed == 1 && changed.FilesSkipped == 1)")
	}
	if !(changed.TotalFiles == 2 && changed.TotalSymbols == 1) {
		t.Fatal("assert failed: !(changed.TotalFiles == 2 && changed.TotalSymbols == 1)")
	}
	v, err := wsActiveCount(db, "main", "", true)
	if err != nil {
		t.Fatal(err)
	}
	if v != 3 {
		t.Fatal("assert failed: v != 3")
	}
	overlay, err := wsExisting(db, "main", "feature")
	if err != nil {
		t.Fatal(err)
	}
	restore := wsScanIndex(h, "/repo", "feature", []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: "a.rs", B: "a"}, rt.Tuple2[string, string]{A: "b.rs", B: "b"}, rt.Tuple2[string, string]{A: "c.rs", B: "c"}}, base, overlay)
	restored, err := wsApplyIndex(db, feature, restore)
	if err != nil {
		t.Fatal(err)
	}
	if !(restored.FilesRemoved == 1 && restored.FilesSkipped == 3 && restored.TotalSymbols == 3) {
		t.Fatal("assert failed: !(restored.FilesRemoved == 1 && restored.FilesSkipped == 3 && restored.TotalSymbols == 3)")
	}
	mainValue := wsScanIndex(h, "/repo", "", []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: "a.rs", B: ""}, rt.Tuple2[string, string]{A: "c.rs", B: "c"}}, base, base)
	after, err := wsApplyIndex(db, repo, mainValue)
	if err != nil {
		t.Fatal(err)
	}
	if !(after.FilesRemoved == 1 && after.FilesIndexed == 1 && after.TotalSymbols == 1) {
		t.Fatal("assert failed: !(after.FilesRemoved == 1 && after.FilesIndexed == 1 && after.TotalSymbols == 1)")
	}
	v2, err := scalar(db, "SELECT COUNT(*) FROM symbols_fts WHERE symbols_fts MATCH 'original OR removed'")
	if err != nil {
		t.Fatal(err)
	}
	if v2 != 0 {
		t.Fatal("assert failed: v2 != 0")
	}
}
