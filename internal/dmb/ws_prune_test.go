package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_WsPrune_WorkspacePrunePreservesFreshPRAndWorkspaceActivityAndClearsOrphanedOverlays(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Clock = sys.FixedClock()
	db, err := wsOpen(h, ":memory:", false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		SqliteClose(db)
	}()
	if err := h.Fs.MakeDirAll("/present"); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"recent", "fallback", "old", "undated"} {
		if err := wsUpsertRepo(h, db, WsRepo{RepoKey: key, MainCheckout: "/present"}, false); err != nil {
			t.Fatal(err)
		}
	}
	if err := wsUpsertRepo(h, db, WsRepo{RepoKey: "missing", MainCheckout: "/absent"}, false); err != nil {
		t.Fatal(err)
	}
	if err := execute(db, "UPDATE repos SET last_sync_ts=2 WHERE repo_key IN ('old','recent'); UPDATE repos SET last_pr_sync_ts=10 WHERE repo_key IN ('recent','missing');"); err != nil {
		t.Fatal(err)
	}
	if err := execute(db, "INSERT INTO workspaces(worktree_key,repo_key,path,updated_at) VALUES('fresh','fallback','/present',11),('orphan','old','/present',20),('gone','recent','/absent',20),('stale','recent','/present',5)"); err != nil {
		t.Fatal(err)
	}
	if err := execute(db, "INSERT INTO worktree_deleted VALUES('recent','gone','x'); INSERT INTO files(repo_key,worktree_key,rel_path,mtime_ns,size,lang,role) VALUES('recent','stale','a',1,1,'text','source'),('recent','','a',1,1,'text','source')"); err != nil {
		t.Fatal(err)
	}
	if err := execute(db, "INSERT INTO prs(repo_key,number,title,synced_at) VALUES('recent',1,'old',2),('recent',2,'new',10); INSERT INTO project_state(repo_key,state_key,source_kind,source_path,updated_at) VALUES('recent','goal','goal','g',9)"); err != nil {
		t.Fatal(err)
	}
	stats, err := wsPruneRows(h, db, 10.0, true)
	if err != nil {
		t.Fatal(err)
	}
	if !(stats.DroppedRepos == 3 && stats.DroppedWorkspaces == 2) {
		t.Fatal("assert failed: !(stats.DroppedRepos == 3 && stats.DroppedWorkspaces == 2)")
	}
	if !(stats.DroppedPrs == 1 && stats.DroppedStates == 1) {
		t.Fatal("assert failed: !(stats.DroppedPrs == 1 && stats.DroppedStates == 1)")
	}
	v, err := scalar(db, "SELECT COUNT(*) FROM repos WHERE repo_key IN ('recent','fallback')")
	if err != nil {
		t.Fatal(err)
	}
	if v != 2 {
		t.Fatal("assert failed: v != 2")
	}
	v2, err := scalar(db, "SELECT COUNT(*) FROM worktree_deleted")
	if err != nil {
		t.Fatal(err)
	}
	if v2 != 0 {
		t.Fatal("assert failed: v2 != 0")
	}
	v3, err := scalar(db, "SELECT COUNT(*) FROM files")
	if err != nil {
		t.Fatal(err)
	}
	if v3 != 1 {
		t.Fatal("assert failed: v3 != 1")
	}
	v4, err := scalar(db, "SELECT COUNT(*) FROM workspaces")
	if err != nil {
		t.Fatal(err)
	}
	if v4 != 1 {
		t.Fatal("assert failed: v4 != 1")
	}
}

func Test_WsPrune_WorkspacePruneRollsBackEarlierDeletionsWhenStateCleanupFails(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Clock = sys.FixedClock()
	db, err := wsOpen(h, ":memory:", false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		SqliteClose(db)
	}()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	if err := wsUpsertRepo(h, db, WsRepo{RepoKey: "active", MainCheckout: "/repo"}, false); err != nil {
		t.Fatal(err)
	}
	if err := wsUpsertRepo(h, db, WsRepo{RepoKey: "missing", MainCheckout: "/missing"}, false); err != nil {
		t.Fatal(err)
	}
	if err := execute(db, "INSERT INTO project_state(repo_key,state_key,source_kind,source_path,updated_at) VALUES('active','s','goal','g',1); CREATE TRIGGER refuse_delete BEFORE DELETE ON project_state BEGIN SELECT RAISE(ABORT,'stop'); END;"); err != nil {
		t.Fatal(err)
	}
	if rt.Try(wsPruneRows(h, db, 10.0, false)).Err == nil {
		t.Fatal("assert failed: rt.Try(wsPruneRows(h, db, 10.0, false)).Err == nil")
	}
	v, err := scalar(db, "SELECT COUNT(*) FROM repos")
	if err != nil {
		t.Fatal(err)
	}
	if v != 2 {
		t.Fatal("assert failed: v != 2")
	}
	if err := execute(db, "DROP TRIGGER refuse_delete"); err != nil {
		t.Fatal(err)
	}
	stats, err := wsPruneRows(h, db, 10.0, false)
	if err != nil {
		t.Fatal(err)
	}
	if !(stats.DroppedRepos == 1 && stats.DroppedStates == 1) {
		t.Fatal("assert failed: !(stats.DroppedRepos == 1 && stats.DroppedStates == 1)")
	}
}
