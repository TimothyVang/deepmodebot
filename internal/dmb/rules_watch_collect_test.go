package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
)

func Test_RulesWatchCollect_RulesWatchRepoFiltersApprovedAndAppendsProposals(t *testing.T) {
	status, err := jsonx.Parse(`{"enabled":true,"items":[{"state":"approved"},{"state":"edit","item":"a","ids":["a1","a2"]}],"proposals":[{"item":"b","id":"b1"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	found := watchRepoEntry("/project", status)
	if found == nil {
		found = new(WatchEntry{Scope: "", Root: "", Label: "", Initialized: true})
	}
	entry := *found
	if !(entry.Files == 2 && len(entry.Changes) == 2) {
		t.Fatal("assert failed: !(entry.Files == 2 && len(entry.Changes) == 2)")
	}
	if !(entry.Changes[0].Sha == "a1,a2" && entry.Changes[1].Kind == "proposal") {
		t.Fatal("assert failed: !(entry.Changes[0].Sha == \"a1,a2\" && entry.Changes[1].Kind == \"proposal\")")
	}
	if watchRepoEntry("/project", jsonx.Value{}) != nil {
		t.Fatal("assert failed: watchRepoEntry(\"/project\", jsonx.Value{}) != nil")
	}
}
