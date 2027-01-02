package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_BoardDB_BoardSchemaUpgradesLegacyRowsOnceAndPreservesNotes(t *testing.T) {
	db, err := openDB(":memory:", false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		SqliteClose(db)
	}()
	if err := execute(db, "CREATE TABLE boards(slug TEXT PRIMARY KEY); INSERT INTO boards VALUES ('legacy')"); err != nil {
		t.Fatal(err)
	}
	if err := boardSchema(db); err != nil {
		t.Fatal(err)
	}
	if err := execute(db, "INSERT INTO notes(body,created_at) VALUES ('kept',1.5)"); err != nil {
		t.Fatal(err)
	}
	if err := boardSchema(db); err != nil {
		t.Fatal(err)
	}
	v, err := scalar(db, "SELECT count(*) FROM boards WHERE slug='legacy' AND paused=0 AND pause_reason='' AND paused_at=0")
	if err != nil {
		t.Fatal(err)
	}
	if v != 1 {
		t.Fatal("assert failed: v != 1")
	}
	v2, err := scalar(db, "SELECT count(*) FROM notes WHERE body='kept' AND kind='note' AND spec_id=''")
	if err != nil {
		t.Fatal(err)
	}
	if v2 != 1 {
		t.Fatal("assert failed: v2 != 1")
	}
	v3, err := scalar(db, "PRAGMA busy_timeout")
	if err != nil {
		t.Fatal(err)
	}
	if v3 != 5000 {
		t.Fatal("assert failed: v3 != 5000")
	}
	v4, err := scalar(db, "PRAGMA foreign_keys")
	if err != nil {
		t.Fatal(err)
	}
	if v4 != 1 {
		t.Fatal("assert failed: v4 != 1")
	}
}

func Test_BoardDB_BoardResolutionPrioritizesExplicitSlugAndSessionBeforeTheLatestPointer(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	dir := "/repo/.scratch/spec-rubric"
	if err := h.Fs.MakeDirAll(dir + "/sessions"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(dir+"/one.db", ""); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(dir+"/two.db", ""); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(dir+"/latest.json", `{"slug":"Two"}`); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(dir+"/sessions/Ab_1.json", `{"slug":"one","session_id":"A.b_1"}`); err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(boardResolve(h, "/repo", nil, nil), new("one")) {
		t.Fatal("assert failed: !rt.Equal(boardResolve(h, \"/repo\", nil, nil), new(\"one\"))")
	}
	h.Env.Set("CODEX_THREAD_ID", "missing")
	if boardResolve(h, "/repo", nil, nil) != nil {
		t.Fatal("assert failed: boardResolve(h, \"/repo\", nil, nil) != nil")
	}
	if !rt.Equal(boardGlobal(h, "/repo"), new("two")) {
		t.Fatal("assert failed: !rt.Equal(boardGlobal(h, \"/repo\"), new(\"two\"))")
	}
	if !rt.Equal(boardResolve(h, "/repo", nil, new("Ab_1")), new("one")) {
		t.Fatal("assert failed: !rt.Equal(boardResolve(h, \"/repo\", nil, new(\"Ab_1\")), new(\"one\"))")
	}
	if !rt.Equal(boardResolve(h, "/repo", new(" __TWO! "), new("Ab_1")), new("two")) {
		t.Fatal("assert failed: !rt.Equal(boardResolve(h, \"/repo\", new(\" __TWO! \"), new(\"Ab_1\")), new(\"two\"))")
	}
	if boardResolve(h, "/repo", new("unknown"), new("Ab_1")) != nil {
		t.Fatal("assert failed: boardResolve(h, \"/repo\", new(\"unknown\"), new(\"Ab_1\")) != nil")
	}
	h.Env.Set("OMP_SESSION_ID", "Ab_1")
	if !rt.Equal(boardResolve(h, "/repo", nil, nil), new("one")) {
		t.Fatal("assert failed: !rt.Equal(boardResolve(h, \"/repo\", nil, nil), new(\"one\"))")
	}
}

func Test_BoardDB_BoardPathsSanitizeNamesAndRejectDanglingDatabaseSymlinks(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	v, err := boardSlug("__A ... B-x_")
	if err != nil {
		t.Fatal(err)
	}
	if v != "a-b-x" {
		t.Fatal("assert failed: v != \"a-b-x\"")
	}
	if rt.Try(boardSlug(".._")).Err == nil {
		t.Fatal("assert failed: rt.Try(boardSlug(\".._\")).Err == nil")
	}
	path, err := boardPath(h, "/repo", "First")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(path, "first.db") {
		t.Fatal("assert failed: !strings.HasSuffix(path, \"first.db\")")
	}
	if err := h.Fs.Symlink("/outside/db", path); err != nil {
		t.Fatal(err)
	}
	if rt.Try(boardPath(h, "/repo", "first")).Err == nil {
		t.Fatal("assert failed: rt.Try(boardPath(h, \"/repo\", \"first\")).Err == nil")
	}
}
