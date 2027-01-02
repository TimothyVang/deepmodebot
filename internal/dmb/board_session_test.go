package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_BoardSession_BoardSessionsUpdateTimestampsAndAppendMatchingEventsAtomically(t *testing.T) {
	db, err := openDB(":memory:", false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		SqliteClose(db)
	}()
	if err := boardSchema(db); err != nil {
		t.Fatal(err)
	}
	if err := execute(db, "INSERT INTO boards(slug,title,spec_lock_sha256,baseline_tree_sha,created_at,updated_at) VALUES ('demo','Demo','','',0,0)"); err != nil {
		t.Fatal(err)
	}
	if err := boardSessionUpdate(db, "demo", BoardSessionChangePause{"  "}, 1.5); err != nil {
		t.Fatal(err)
	}
	v, err := scalar(db, "SELECT count(*) FROM boards WHERE paused=1 AND paused_at=1.5 AND pause_reason='paused by operator'")
	if err != nil {
		t.Fatal(err)
	}
	if v != 1 {
		t.Fatal("assert failed: v != 1")
	}
	var reason strings.Builder
	reason.WriteString("   ")
	for range 241 {
		reason.WriteString("é")
	}
	if err := boardSessionUpdate(db, "demo", BoardSessionChangePause{reason.String()}, 2.0); err != nil {
		t.Fatal(err)
	}
	v2, err := scalar(db, "SELECT count(*) FROM events WHERE action='pause' AND length(detail)=240 AND created_at=2")
	if err != nil {
		t.Fatal(err)
	}
	if v2 != 1 {
		t.Fatal("assert failed: v2 != 1")
	}
	if err := boardSessionUpdate(db, "demo", BoardSessionChangeAttach{"new"}, 3.0); err != nil {
		t.Fatal(err)
	}
	v3, err := scalar(db, "SELECT count(*) FROM boards WHERE session_id='new' AND paused=1 AND updated_at=3")
	if err != nil {
		t.Fatal(err)
	}
	if v3 != 1 {
		t.Fatal("assert failed: v3 != 1")
	}
	if err := boardSessionUpdate(db, "demo", BoardSessionChangeResume{}, 4.0); err != nil {
		t.Fatal(err)
	}
	v4, err := scalar(db, "SELECT count(*) FROM boards WHERE paused=0 AND pause_reason='' AND paused_at=0 AND updated_at=4")
	if err != nil {
		t.Fatal(err)
	}
	if v4 != 1 {
		t.Fatal("assert failed: v4 != 1")
	}
	v5, err := scalar(db, "SELECT count(*) FROM events WHERE spec_id='' AND score=0")
	if err != nil {
		t.Fatal(err)
	}
	if v5 != 4 {
		t.Fatal("assert failed: v5 != 4")
	}
	if err := execute(db, "CREATE TRIGGER prevent_event BEFORE INSERT ON events BEGIN SELECT RAISE(ABORT,'event unavailable'); END"); err != nil {
		t.Fatal(err)
	}
	if rt.TryUnit(boardSessionUpdate(db, "demo", BoardSessionChangePause{"rollback"}, 5.0)).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(boardSessionUpdate(db, \"demo\", BoardSessionChangePause{\"rollback\"}, 5.0)).Err == nil")
	}
	v6, err := scalar(db, "SELECT count(*) FROM boards WHERE paused=0 AND updated_at=4")
	if err != nil {
		t.Fatal(err)
	}
	if v6 != 1 {
		t.Fatal("assert failed: v6 != 1")
	}
}

func Test_BoardSession_BoardPointersWriteTheSameRecordForLatestAndTheSelectedSession(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Clock = sys.FixedClock()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	if err := boardPointers(h, "/repo", "first", "Ab_1"); err != nil {
		t.Fatal(err)
	}
	dir := "/repo/.scratch/spec-rubric"
	latest, err := h.Fs.ReadText(dir + "/latest.json")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(latest, "\n") {
		t.Fatal("assert failed: !strings.HasSuffix(latest, \"\\n\")")
	}
	v, err := h.Fs.ReadText(dir + "/sessions/Ab_1.json")
	if err != nil {
		t.Fatal(err)
	}
	if latest != v {
		t.Fatal("assert failed: latest != v")
	}
	if boardPointer(h, dir+"/latest.json", "slug") != "first" {
		t.Fatal("assert failed: boardPointer(h, dir + \"/latest.json\", \"slug\") != \"first\"")
	}
	if err := boardPointers(h, "/repo", "second", ""); err != nil {
		t.Fatal(err)
	}
	if boardPointer(h, dir+"/latest.json", "slug") != "second" {
		t.Fatal("assert failed: boardPointer(h, dir + \"/latest.json\", \"slug\") != \"second\"")
	}
	if boardPointer(h, dir+"/sessions/Ab_1.json", "slug") != "first" {
		t.Fatal("assert failed: boardPointer(h, dir + \"/sessions/Ab_1.json\", \"slug\") != \"first\"")
	}
}
