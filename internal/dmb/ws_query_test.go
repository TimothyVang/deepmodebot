package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_WsQuery_WorkspaceQueriesQuoteFTSTermsAndPreserveTokenPrefixes(t *testing.T) {
	if wsFtsQuery(` "foo"*  a"b OR * `) != `"foo"* "a""b" "OR" "*"` {
		t.Fatal("assert failed: wsFtsQuery(` \"foo\"*  a\"b OR * `) != `\"foo\"* \"a\"\"b\" \"OR\" \"*\"`")
	}
	if wsFtsQuery("\"\"   ") != "" {
		t.Fatal("assert failed: wsFtsQuery(\"\\\"\\\"   \") != \"\"")
	}
}

func Test_WsQuery_WorkspaceQueriesShadowReplacedFilesAndHideWorktreeDeletionsBeforeRanking(t *testing.T) {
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
	mainValue := WsRepo{RepoKey: "main", WorktreeKey: "main", Name: "demo"}
	branch := WsRepo{RepoKey: "main", WorktreeKey: "branch", Name: "demo"}
	if err := wsUpsertRepo(h, db, mainValue, true); err != nil {
		t.Fatal(err)
	}
	if err := execute(db, "INSERT INTO files(id,repo_key,worktree_key,rel_path,mtime_ns,size,lang,role) VALUES (1,'main','','a.rs',0,0,'rs','src'),(2,'main','','b.rs',0,0,'rs','src'),(3,'main','','c.rs',0,0,'rs','src'),(4,'main','branch','a.rs',0,0,'rs','src')"); err != nil {
		t.Fatal(err)
	}
	if err := execute(db, "INSERT INTO symbols(file_id,repo_key,worktree_key,rel_path,name,kind,line,signature) VALUES (1,'main','','a.rs','original','fn',1,'fn original()'),(2,'main','','b.rs','deleted','fn',2,'fn deleted()'),(3,'main','','c.rs','common','fn',3,'fn common()'),(4,'main','branch','a.rs','replacement','fn',4,'fn replacement()')"); err != nil {
		t.Fatal(err)
	}
	if err := execute(db, "INSERT INTO worktree_deleted VALUES('main','branch','b.rs')"); err != nil {
		t.Fatal(err)
	}
	list, err := wsHits(db, nil, new(branch), 10)
	if err != nil {
		t.Fatal(err)
	}
	if !(len(list) == 2 && list[0].Name == "replacement" && list[1].Name == "common") {
		t.Fatal("assert failed: !(len(list) == 2 && list[0].Name == \"replacement\" && list[1].Name == \"common\")")
	}
	v, err := wsHits(db, new("original"), new(branch), 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(v) != 0 {
		t.Fatal("assert failed: len(v) != 0")
	}
	v2, err := wsHits(db, new("deleted"), new(branch), 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(v2) != 0 {
		t.Fatal("assert failed: len(v2) != 0")
	}
	found, err := wsHits(db, new("rep*"), new(branch), 0)
	if err != nil {
		t.Fatal(err)
	}
	if !(len(found) == 1 && found[0].Line == 4 && found[0].RepoName == "demo") {
		t.Fatal("assert failed: !(len(found) == 1 && found[0].Line == 4 && found[0].RepoName == \"demo\")")
	}
	v3, err := wsHits(db, new("original"), new(mainValue), 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(v3) != 1 {
		t.Fatal("assert failed: len(v3) != 1")
	}
	v4, err := wsHits(db, new("replacement"), nil, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(v4) != 0 {
		t.Fatal("assert failed: len(v4) != 0")
	}
	v5, err := wsHits(db, nil, nil, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(v5) != 4 {
		t.Fatal("assert failed: len(v5) != 4")
	}
}

func Test_WsQuery_WorkspaceQueryLabelsResultsFromDistinctReposWhileSymbolsStaysUnprefixed(t *testing.T) {
	h := &Host{}
	h.Stdio = sys.CaptureStdio()
	opts := WsOpts{Cmd: "query", AllRepos: true, MaxBytes: 1400, Limit: 15, Depth: 2, Days: 30.0, Format: "text"}
	rows := []WsQueryHit{WsQueryHit{Kind: "fn", Line: 3, Name: "go", RelPath: "a.rs", RepoName: "alpha", Signature: "fn go()"}, WsQueryHit{Kind: "fn", Line: 4, Name: "go", RelPath: "b.rs", RepoName: "beta", Signature: "fn go()"}}
	if err := wsQueryPrint(h, opts, new("go"), rows); err != nil {
		t.Fatal(err)
	}
	v, err := h.Stdio.StdoutText()
	if err != nil {
		t.Fatal(err)
	}
	if v != "[alpha] a.rs:3 fn fn go()\n[beta] b.rs:4 fn fn go()\n" {
		t.Fatal("assert failed: v != \"[alpha] a.rs:3 fn fn go()\\n[beta] b.rs:4 fn fn go()\\n\"")
	}
	h.Stdio.ClearStdout()
	opts.Cmd = "symbols"
	if err := wsQueryPrint(h, opts, nil, rows); err != nil {
		t.Fatal(err)
	}
	v2, err := h.Stdio.StdoutText()
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "a.rs:3 fn fn go()\nb.rs:4 fn fn go()\n" {
		t.Fatal("assert failed: v2 != \"a.rs:3 fn fn go()\\nb.rs:4 fn fn go()\\n\"")
	}
}
