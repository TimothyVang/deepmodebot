package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
)

func Test_WsOverview_WorkspaceOverviewSortsCurrentAndPRWorktreesFirstAndCountsDetachedExtras(t *testing.T) {
	var lines []string
	v, err := jsonx.Parse(`{"path":"/gone","is_detached":1}`)
	if err != nil {
		t.Fatal(err)
	}
	v2, err := jsonx.Parse(`{"path":"/main","branch":"main","is_main":1}`)
	if err != nil {
		t.Fatal(err)
	}
	v3, err := jsonx.Parse(`{"path":"/feature/","branch":"z","pr":{"number":4},"source":"manual"}`)
	if err != nil {
		t.Fatal(err)
	}
	v4, err := jsonx.Parse(`{"path":"/here","worktree_key":"here","head_sha":"a1","is_dirty":1,"dirty_count":2}`)
	if err != nil {
		t.Fatal(err)
	}
	trees := []jsonx.Value{v, v2, v3, v4}
	wsOverviewTrees(&lines, trees, "here")
	if strings.Join(lines, "\n") != "worktrees (4): (+1 more)\n  * here (detached@a1) dirty(2)\n    feature (z) [manual] PR#4\n    main (main)" {
		t.Fatal("assert failed: strings.Join(lines, \"\\n\") != \"worktrees (4): (+1 more)\\n  * here (detached@a1) dirty(2)\\n    feature (z) [manual] PR#4\\n    main (main)\"")
	}
}

func Test_WsOverview_WorkspaceOverviewFormatsPRMetadataAndRespectsUTF8ByteBudgets(t *testing.T) {
	pr, err := jsonx.Parse(`{"number":3,"head_branch":"new","title":"fix  issue","is_draft":1,"merge_state":"CLEAN","checks_summary":"ok"}`)
	if err != nil {
		t.Fatal(err)
	}
	if wsOverviewPr(pr) != "#3[new] fix issue (draft, CLEAN, ok)" {
		t.Fatal("assert failed: wsOverviewPr(pr) != \"#3[new] fix issue (draft, CLEAN, ok)\"")
	}
	if wsTruncate("界x", 2) != "" {
		t.Fatal("assert failed: wsTruncate(\"界x\", 2) != \"\"")
	}
	if wsTruncate("界界界", 8) != "界\n..." {
		t.Fatal("assert failed: wsTruncate(\"界界界\", 8) != \"界\\n...\"")
	}
	if wsTruncate("testing", 5) != "te..." {
		t.Fatal("assert failed: wsTruncate(\"testing\", 5) != \"te...\"")
	}
}
