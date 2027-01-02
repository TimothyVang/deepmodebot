package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_WsLists_WorkspaceListingFormatsDetachedCheckoutsPRLinksAndEmptyIndexes(t *testing.T) {
	tree, err := jsonx.Parse(`{"path":"/src","head_sha":"123","is_dirty":1,"dirty_count":3,"source":"git+orca","pr":{"number":42}}`)
	if err != nil {
		t.Fatal(err)
	}
	if wsWorkspaceLine(tree) != "/src [detached@123] dirty(3) (git+orca) PR#42" {
		t.Fatal("assert failed: wsWorkspaceLine(tree) != \"/src [detached@123] dirty(3) (git+orca) PR#42\"")
	}
	clean, err := jsonx.Parse(`{"path":"/main","branch":"main"}`)
	if err != nil {
		t.Fatal(err)
	}
	if wsWorkspaceLine(clean) != "/main [main] clean (git)" {
		t.Fatal("assert failed: wsWorkspaceLine(clean) != \"/main [main] clean (git)\"")
	}
	if wsListOutput([]jsonx.Value{}, false, false) != "no workspaces indexed\n" {
		t.Fatal("assert failed: wsListOutput([]jsonx.Value{}, false, false) != \"no workspaces indexed\\n\"")
	}
	if wsListOutput([]jsonx.Value{}, true, false) != "no open PRs indexed\n" {
		t.Fatal("assert failed: wsListOutput([]jsonx.Value{}, true, false) != \"no open PRs indexed\\n\"")
	}
	doc, err := jsonx.Parse(wsListOutput([]jsonx.Value{tree}, false, true))
	if err != nil {
		t.Fatal(err)
	}
	v, ok := doc.Get("count")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v.AsInt64(), new(int64(1))) {
		t.Fatal("assert failed: !rt.Equal(v.AsInt64(), new(int64(1)))")
	}
	v2, ok2 := doc.Get("workspaces")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if v2.Len() != 1 {
		t.Fatal("assert failed: v2.Len() != 1")
	}
}

func Test_WsLists_WorkspaceListingPreservesDraftAndMergeReviewDetails(t *testing.T) {
	pr, err := jsonx.Parse(`{"number":7,"is_draft":1,"head_branch":"fix","base_branch":"main","title":"Bug fix","merge_state":"CLEAN","review_decision":"APPROVED","checks_summary":"2 passed","worktree_path":"/fix"}`)
	if err != nil {
		t.Fatal(err)
	}
	if wsPrLine(pr) != "#7 [draft fix->main] Bug fix | CLEAN, APPROVED, 2 passed | wt=/fix" {
		t.Fatal("assert failed: wsPrLine(pr) != \"#7 [draft fix->main] Bug fix | CLEAN, APPROVED, 2 passed | wt=/fix\"")
	}
	basic, err := jsonx.Parse(`{"number":2,"head_branch":"topic","base_branch":"main","title":"Feature","worktree_path":null}`)
	if err != nil {
		t.Fatal(err)
	}
	if wsPrLine(basic) != "#2 [topic->main] Feature | OPEN | wt=none" {
		t.Fatal("assert failed: wsPrLine(basic) != \"#2 [topic->main] Feature | OPEN | wt=none\"")
	}
}
