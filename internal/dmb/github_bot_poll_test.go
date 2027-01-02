package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_GithubBotPoll_BotPollRequestsOnlyTheViewAndListFieldsUsedByEachTarget(t *testing.T) {
	poll := GhbPoll{Repos: []string{"team/demo"}, Item: "issue:13", DryRun: true, Tracked: 4}
	if !rt.Equal(ghbPollArgs("team/demo", poll.Item), []string{"issue", "view", "13", "-R", "team/demo", "--json", "number,title,state,labels"}) {
		t.Fatal("assert failed: !rt.Equal(ghbPollArgs(\"team/demo\", poll.Item), []string{\"issue\", \"view\", \"13\", \"-R\", \"team/demo\", \"--json\", \"number,title,state,labels\"})")
	}
	if ghbPollArgs("team/demo", "pr:1")[6] != "number,title,headRefOid,isDraft,state" {
		t.Fatal("assert failed: ghbPollArgs(\"team/demo\", \"pr:1\")[6] != \"number,title,headRefOid,isDraft,state\"")
	}
	summary := ghbPollSummary("team/demo", poll, `{"title":"Title\nLine","state":"OPEN"}`)
	if summary != `bot: polled team/demo#issue:13 (state=OPEN, title="Title\nLine", dry_run=true, tracked=4)` {
		t.Fatal("assert failed: summary != `bot: polled team/demo#issue:13 (state=OPEN, title=\"Title\\nLine\", dry_run=true, tracked=4)`")
	}
	poll.Item = ""
	if ghbPollArgs("team/demo", "")[1] != "list" {
		t.Fatal("assert failed: ghbPollArgs(\"team/demo\", \"\")[1] != \"list\"")
	}
	if ghbPollSummary("team/demo", poll, "[{},{}]") != "bot: polled team/demo (2 open PRs, dry_run=true, tracked=4)" {
		t.Fatal("assert failed: ghbPollSummary(\"team/demo\", poll, \"[{},{}]\") != \"bot: polled team/demo (2 open PRs, dry_run=true, tracked=4)\"")
	}
}
