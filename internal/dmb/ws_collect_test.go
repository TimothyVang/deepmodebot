package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_WsCollect_WorkspaceCollectionJoinsByRepoBranchAndWorktreeAndPreservesJSONTypes(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	db, err := wsOpen(h, ":memory:", false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		SqliteClose(db)
	}()
	if err := execute(db, `INSERT INTO repos(repo_key,name,main_checkout,common_dir) VALUES('r','one','',''),('s','two','','');
            INSERT INTO workspaces(repo_key,worktree_key,path,branch,is_main,is_dirty)
                VALUES('r','side','/a','topic',0,0),('r','r','/z','topic',1,1),('s','s','/s','topic',1,0);
            INSERT INTO prs(repo_key,number,title,head_branch,is_draft)
                VALUES('r',4,'older','topic',0),('r',5,'newer','topic',1),('s',8,'other','',0);
            INSERT INTO project_state(repo_key,worktree_key,state_key,source_kind,source_path)
                VALUES('r','r','one','manifest','one.json');`); err != nil {
		t.Fatal(err)
	}
	rows, err := wsCollectWorkspaces(db, new("r"))
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatal("assert failed: len(rows) != 2")
	}
	pr, ok := rows[0].Get("pr")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	v, ok2 := pr.Get("number")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if rt.Or(v.AsInt64(), 0) != 5 {
		t.Fatal("assert failed: rt.Or(v.AsInt64(), 0) != 5")
	}
	v2, ok3 := pr.Get("is_draft")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Or(v2.AsBool(), false) {
		t.Fatal("assert failed: !rt.Or(v2.AsBool(), false)")
	}
	v3, ok4 := rows[0].Get("project_state")
	if !ok4 {
		t.Fatal(rt.NotFound{})
	}
	if v3.Len() != 1 {
		t.Fatal("assert failed: v3.Len() != 1")
	}
	v4, ok5 := rows[1].Get("project_state")
	if !ok5 {
		t.Fatal(rt.NotFound{})
	}
	if v4.Len() != 0 {
		t.Fatal("assert failed: v4.Len() != 0")
	}
	v5, err := wsCollectStates(db, new("s"))
	if err != nil {
		t.Fatal(err)
	}
	if len(v5) != 0 {
		t.Fatal("assert failed: len(v5) != 0")
	}
	prs, err := wsCollectPrs(db, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(prs) != 3 {
		t.Fatal("assert failed: len(prs) != 3")
	}
	v6, ok6 := prs[0].Get("worktree_path")
	if !ok6 {
		t.Fatal(rt.NotFound{})
	}
	if rt.Or(v6.AsString(), "") != "/z" {
		t.Fatal("assert failed: rt.Or(v6.AsString(), \"\") != \"/z\"")
	}
	v7, ok7 := prs[0].Get("worktree_dirty")
	if !ok7 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Or(v7.AsBool(), false) {
		t.Fatal("assert failed: !rt.Or(v7.AsBool(), false)")
	}
	v8, ok8 := prs[2].Get("worktree_path")
	if !ok8 {
		t.Fatal(rt.NotFound{})
	}
	if !v8.IsNull() {
		t.Fatal("assert failed: !v8.IsNull()")
	}
}

func Test_WsCollect_WorkspaceRolePathsExcludeOverriddenRolesAndDeletedBaseFiles(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	db, err := wsOpen(h, ":memory:", false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		SqliteClose(db)
	}()
	if err := execute(db, `INSERT INTO repos(repo_key,name,main_checkout,common_dir) VALUES('r','one','','');
            INSERT INTO files(repo_key,worktree_key,rel_path,mtime_ns,size,lang,role)
                VALUES('r','','a.md',0,0,'md','doc'),('r','','b.md',0,0,'md','doc'),
                      ('r','','long.md',0,0,'md','doc'),('r','side','a.md',0,0,'md','other'),
                      ('r','side','z.md',0,0,'md','doc');
            INSERT INTO worktree_deleted(repo_key,worktree_key,rel_path) VALUES('r','side','b.md');`); err != nil {
		t.Fatal(err)
	}
	repo := WsRepo{RepoKey: "r", WorktreeKey: "side"}
	docs, err := wsRoles(db, repo, "doc")
	if err != nil {
		t.Fatal(err)
	}
	if !(len(docs) == 2 && docs[0] == "z.md" && docs[1] == "long.md") {
		t.Fatal("assert failed: !(len(docs) == 2 && docs[0] == \"z.md\" && docs[1] == \"long.md\")")
	}
}
