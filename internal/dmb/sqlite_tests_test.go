package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_SqliteTests_AClosedWALDatabaseReadsThroughAHandleThatRefusesWrites(t *testing.T) {
	h := &Host{}
	h.Fs = sys.SystemFs()
	h.Env = sys.SystemEnv()
	h.Process = sys.SystemProcess()
	h.Random = sys.LiveRandom()
	folder, err := rvFixtureRoot(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = h.Fs.RemoveTree(folder)
	}()
	path := nativeJoin(folder, "closed.db")
	writer, err := openDB(path, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := execute(writer, "PRAGMA journal_mode=WAL; CREATE TABLE notes(n INTEGER); INSERT INTO notes VALUES (7); PRAGMA wal_checkpoint(TRUNCATE);"); err != nil {
		t.Fatal(err)
	}
	SqliteClose(writer)
	for _, suffix := range []string{"-wal", "-shm"} {
		_ = h.Fs.Remove(path + suffix)
	}
	reader, err := openDB(path, true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		SqliteClose(reader)
	}()
	v, err := scalar(reader, "SELECT n FROM notes")
	if err != nil {
		t.Fatal(err)
	}
	if v != 7 {
		t.Fatal("assert failed: v != 7")
	}
	if rt.TryUnit(execute(reader, "INSERT INTO notes VALUES (8)")).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(execute(reader, \"INSERT INTO notes VALUES (8)\")).Err == nil")
	}
	v2, err := scalar(reader, "SELECT count(*) FROM notes")
	if err != nil {
		t.Fatal(err)
	}
	if v2 != 1 {
		t.Fatal("assert failed: v2 != 1")
	}
}
