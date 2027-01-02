package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_WsPrs_WorkspacePRRollupOrdersFailuresPendingAndPassedChecks(t *testing.T) {
	checks, err := jsonx.Parse(`[{"conclusion":"skipped"},{"state":"Success"},{"state":"ERROR"},{"conclusion":null,"state":"failure"},{"conclusion":"ACTION_REQUIRED"},0]`)
	if err != nil {
		t.Fatal(err)
	}
	if wsPrChecks(checks) != "fail:2,pending:1,pass:2" {
		t.Fatal("assert failed: wsPrChecks(checks) != \"fail:2,pending:1,pass:2\"")
	}
	if wsPrChecks(jsonx.Value{}) != "" {
		t.Fatal("assert failed: wsPrChecks(jsonx.Value{}) != \"\"")
	}
}

func Test_WsPrs_WorkspacePRRefreshUpsertsByNumberAndOnlyFreshArraysRemoveStaleRows(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	db, err := wsOpen(h, ":memory:", false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		SqliteClose(db)
	}()
	if err := execute(db, "INSERT INTO repos(repo_key,name,main_checkout,common_dir) VALUES('r','test','',''),('s','other','',''); INSERT INTO prs(repo_key,number,title) VALUES('r',1,'old'),('s',1,'keep')"); err != nil {
		t.Fatal(err)
	}
	repo := WsRepo{RepoKey: "r"}
	v, err := wsPrCached(db, "r")
	if err != nil {
		t.Fatal(err)
	}
	count, cached, err := wsApplyPrs(db, repo, v)
	if err != nil {
		t.Fatal(err)
	}
	if !(cached && count == 1) {
		t.Fatal("assert failed: !(cached && count == 1)")
	}
	v2, err := wsPrLastSync(db, "r")
	if err != nil {
		t.Fatal(err)
	}
	if v2 != 0.0 {
		t.Fatal("assert failed: v2 != 0.0")
	}
	items, err := jsonx.Parse(`[{},{"number":2,"title":"first"},{"number":2,"title":" second   title ","isDraft":true}]`)
	if err != nil {
		t.Fatal(err)
	}
	total, hit, err := wsApplyPrs(db, repo, WsPrsFresh{Items: items, Now: 2.5})
	if err != nil {
		t.Fatal(err)
	}
	if !(!hit && total == 1) {
		t.Fatal("assert failed: !(!hit && total == 1)")
	}
	v3, err := wsPrLastSync(db, "r")
	if err != nil {
		t.Fatal(err)
	}
	if v3 != 2.5 {
		t.Fatal("assert failed: v3 != 2.5")
	}
	v4, err := scalar(db, "SELECT COUNT(*) FROM prs WHERE repo_key='r' AND number=2 AND is_draft=1 AND title='second title'")
	if err != nil {
		t.Fatal(err)
	}
	if v4 != 1 {
		t.Fatal("assert failed: v4 != 1")
	}
	empty, err := jsonx.Parse("[]")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := wsApplyPrs(db, repo, WsPrsFresh{Items: empty, Now: 3.0}); err != nil {
		t.Fatal(err)
	}
	v5, err := scalar(db, "SELECT COUNT(*) FROM prs")
	if err != nil {
		t.Fatal(err)
	}
	if v5 != 1 {
		t.Fatal("assert failed: v5 != 1")
	}
	v6, err := scalar(db, "SELECT COUNT(*) FROM prs WHERE repo_key='s'")
	if err != nil {
		t.Fatal(err)
	}
	if v6 != 1 {
		t.Fatal("assert failed: v6 != 1")
	}
}
