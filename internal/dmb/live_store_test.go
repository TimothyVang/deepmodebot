package dmb

import (
	"slices"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_LiveStore_AStaleCompletionCannotOverwriteACancelledStudioRun(t *testing.T) {
	db, err := openDB(":memory:", false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		SqliteClose(db)
	}()
	if err := migrateStudioDB(db); err != nil {
		t.Fatal(err)
	}
	if err := execute(db, "INSERT INTO threads(thread_id,created_at,updated_at) VALUES ('thread','before','before')"); err != nil {
		t.Fatal(err)
	}
	tValue := LiveThread{
		ID:        "thread",
		Harness:   "codex",
		Model:     "",
		Repo:      ".",
		Dir:       ".",
		Base:      "",
		Assistant: "deepmode-worker",
		Values:    "{\"messages\":[]}",
	}
	r := LiveRun{
		ID:      "r",
		Trace:   "r",
		Thread:  tValue.ID,
		Name:    "task",
		Harness: "codex",
		Start:   "before",
		Inputs:  "{}",
		Kind:    "chain",
		Status:  "running",
		Outputs: "{}",
		Tags:    "[]",
	}
	if err := claimThread(db, tValue, r); err != nil {
		t.Fatal(err)
	}
	if rt.TryUnit(claimThread(db, tValue, r)).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(claimThread(db, tValue, r)).Err == nil")
	}
	if err := execute(db, "UPDATE runs SET status='error',error='cancelled'; UPDATE threads SET status='idle'"); err != nil {
		t.Fatal(err)
	}
	r.Status = "success"
	if rt.TryUnit(finishLive(db, tValue, r, "idle", new(""), "codex")).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(finishLive(db, tValue, r, \"idle\", new(\"\"), \"codex\")).Err == nil")
	}
	v, err := scalar(db, "SELECT count(*) FROM runs WHERE error='cancelled'")
	if err != nil {
		t.Fatal(err)
	}
	if v != 1 {
		t.Fatal("assert failed: v != 1")
	}
	v2, err := scalar(db, "SELECT count(*) FROM checkpoints")
	if err != nil {
		t.Fatal(err)
	}
	if v2 != 0 {
		t.Fatal("assert failed: v2 != 0")
	}
}

func Test_LiveStore_CheckpointPersistenceFailureRollsBackBothTaskAndThreadState(t *testing.T) {
	db, err := openDB(":memory:", false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		SqliteClose(db)
	}()
	if err := migrateStudioDB(db); err != nil {
		t.Fatal(err)
	}
	if err := execute(db, "INSERT INTO threads(thread_id,created_at,updated_at) VALUES ('thread','before','before')"); err != nil {
		t.Fatal(err)
	}
	tValue := LiveThread{
		ID:        "thread",
		Harness:   "codex",
		Model:     "",
		Repo:      ".",
		Dir:       ".",
		Base:      "",
		Assistant: "deepmode-worker",
		Values:    "{\"messages\":[]}",
	}
	r := LiveRun{
		ID:      "r",
		Trace:   "r",
		Thread:  tValue.ID,
		Name:    "task",
		Harness: "codex",
		Start:   "before",
		Inputs:  "{}",
		Kind:    "chain",
		Status:  "running",
		Outputs: "{}",
		Tags:    "[]",
	}
	if err := claimThread(db, tValue, r); err != nil {
		t.Fatal(err)
	}
	if err := execute(db, "CREATE TRIGGER reject_cp BEFORE INSERT ON checkpoints BEGIN SELECT RAISE(ABORT,'no quota'); END"); err != nil {
		t.Fatal(err)
	}
	r.Status = "success"
	if rt.TryUnit(finishLive(db, tValue, r, "idle", new(""), "codex")).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(finishLive(db, tValue, r, \"idle\", new(\"\"), \"codex\")).Err == nil")
	}
	v, err := threadStatus(db, "thread")
	if err != nil {
		t.Fatal(err)
	}
	if v != "busy" {
		t.Fatal("assert failed: v != \"busy\"")
	}
	v2, err := activeRuns(db, "thread")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(v2, "r") {
		t.Fatal("assert failed: !slices.Contains(v2, \"r\")")
	}
	if err := execute(db, "DROP TRIGGER reject_cp"); err != nil {
		t.Fatal(err)
	}
	if err := finishLive(db, tValue, r, "idle", new(""), "codex"); err != nil {
		t.Fatal(err)
	}
	v3, err := scalar(db, "SELECT count(*) FROM checkpoints WHERE turn_index=1")
	if err != nil {
		t.Fatal(err)
	}
	if v3 != 1 {
		t.Fatal("assert failed: v3 != 1")
	}
}
