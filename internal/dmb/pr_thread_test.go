package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_PrThread_PRViewerKeepsIssueAndPullURLsDistinctAndRejectsOtherOrigins(t *testing.T) {
	found := ptURL(" https://github.com/x-y/re.po/issues/34#comment-1 ")
	if found == nil {
		found = new(rt.Tuple3[string, int, string]{A: "", B: 0, C: ""})
	}
	repo, number, kind := (*found).A, (*found).B, (*found).C
	if !(repo == "x-y/re.po" && number == 34 && kind == "issue") {
		t.Fatal("assert failed: !(repo == \"x-y/re.po\" && number == 34 && kind == \"issue\")")
	}
	if ptURL("https://github.com/x/y/pull/1/files") == nil {
		t.Fatal("assert failed: ptURL(\"https://github.com/x/y/pull/1/files\") == nil")
	}
	if ptURL("https://github.com.example/x/y/issues/1") != nil {
		t.Fatal("assert failed: ptURL(\"https://github.com.example/x/y/issues/1\") != nil")
	}
	if ptURL("https://github.com/x/y/issues/1a") != nil {
		t.Fatal("assert failed: ptURL(\"https://github.com/x/y/issues/1a\") != nil")
	}
	if !(ptRepo("a/repo") && !ptRepo("a/repo/x")) {
		t.Fatal("assert failed: !(ptRepo(\"a/repo\") && !ptRepo(\"a/repo/x\"))")
	}
}

func Test_PrThread_PRStatePrefersTheMergeTimestampWhenAvailable(t *testing.T) {
	issue, err := jsonx.Parse(`{"number":45,"pull_request":{"merged_at":"today"},"state":"closed"}`)
	if err != nil {
		t.Fatal(err)
	}
	meta := ptMeta("x/y", issue)
	if !(boardDisplay(meta, "kind", "") == "pr" && boardDisplay(meta, "state", "") == "merged") {
		t.Fatal("assert failed: !(boardDisplay(meta, \"kind\", \"\") == \"pr\" && boardDisplay(meta, \"state\", \"\") == \"merged\")")
	}
}
