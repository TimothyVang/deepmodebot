package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_GithubCleanupManifest_GitHubBotCleanupRequiresCompletedJobsWithoutLingeringWork(t *testing.T) {
	item, err := jsonx.Parse(`{"status":"reviewed","workspaceCleanupReady":true,"workspaceSessions":[]}`)
	if err != nil {
		t.Fatal(err)
	}
	if err := ghbJobReady("pr", item); err != nil {
		t.Fatal(err)
	}
	if ghbCompleted("issue", item) {
		t.Fatal("assert failed: ghbCompleted(\"issue\", item)")
	}
	v, err := jsonx.Parse(`{"status":"merged","pendingComments":[1]}`)
	if err != nil {
		t.Fatal(err)
	}
	if ghbCompleted("pr", v) {
		t.Fatal("assert failed: ghbCompleted(\"pr\", v)")
	}
	v2, err := jsonx.Parse(`{"status":"closed"}`)
	if err != nil {
		t.Fatal(err)
	}
	if rt.TryUnit(ghbJobReady("pr", v2)).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(ghbJobReady(\"pr\", v2)).Err == nil")
	}
	v3, err := jsonx.Parse(`{"heads":{"a":"before-install"}}`)
	if err != nil {
		t.Fatal(err)
	}
	if !ghbBaseline(v3) {
		t.Fatal("assert failed: !ghbBaseline(v3)")
	}
	v4, err := jsonx.Parse("{\"heads\":{}}")
	if err != nil {
		t.Fatal(err)
	}
	if ghbBaseline(v4) {
		t.Fatal("assert failed: ghbBaseline(v4)")
	}
	if !rt.Equal(ghbAlias("owner-a/repo", []string{"Owner/a-repo"}), new("Owner/a-repo")) {
		t.Fatal("assert failed: !rt.Equal(ghbAlias(\"owner-a/repo\", []string{\"Owner/a-repo\"}), new(\"Owner/a-repo\"))")
	}
}

func Test_GithubCleanupManifest_GitHubBotCleanupAcceptsOnlyExactTaskOwnedWorktreesCachesAndRefs(t *testing.T) {
	if !(ghbJobPath("pr", 12, "pr12-v23") && !ghbJobPath("pr", 12, "pr12-v01")) {
		t.Fatal("assert failed: !(ghbJobPath(\"pr\", 12, \"pr12-v23\") && !ghbJobPath(\"pr\", 12, \"pr12-v01\"))")
	}
	if !(ghbJobPath("issue", 1, "issue1-impl") && !ghbJobPath("issue", 1, "../../issue1")) {
		t.Fatal("assert failed: !(ghbJobPath(\"issue\", 1, \"issue1-impl\") && !ghbJobPath(\"issue\", 1, \"../../issue1\"))")
	}
	if ghbJobPath("issue", 1, "issue10") {
		t.Fatal("assert failed: ghbJobPath(\"issue\", 1, \"issue10\")")
	}
	if !(ghbCacheFile("pkg/.scratch/tmp/install") && ghbCacheFile("node_modules/package/readme")) {
		t.Fatal("assert failed: !(ghbCacheFile(\"pkg/.scratch/tmp/install\") && ghbCacheFile(\"node_modules/package/readme\"))")
	}
	if !(!ghbCacheFile("node_modules/.env.local") && !ghbCacheFile(".scratch/tmp")) {
		t.Fatal("assert failed: !(!ghbCacheFile(\"node_modules/.env.local\") && !ghbCacheFile(\".scratch/tmp\"))")
	}
	item, err := jsonx.Parse(`{"workspaceRefs":{"refs/bot/pr/1":"refs/pull/1/head"}}`)
	if err != nil {
		t.Fatal(err)
	}
	v, err := ghbJobRefs("pr", 1, item)
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(v, []string{"refs/pull/1/head"}) {
		t.Fatal("assert failed: !rt.Equal(v, []string{\"refs/pull/1/head\"})")
	}
	if rt.Try(ghbJobRefs("pr", 2, item)).Err == nil {
		t.Fatal("assert failed: rt.Try(ghbJobRefs(\"pr\", 2, item)).Err == nil")
	}
}

func Test_GithubCleanupManifest_GitHubCloneCleanupNeedsAtLeastOneCompletedJobAndNoOutstandingSessions(t *testing.T) {
	var items rt.Map[string, jsonx.Value]
	v, err := jsonx.Parse(`{"heads":{"a":"before-install"}}`)
	if err != nil {
		t.Fatal(err)
	}
	items.Insert("org/repo#issue:1", v)
	if rt.Try(ghbCloneRefs("org/repo", items)).Err == nil {
		t.Fatal("assert failed: rt.Try(ghbCloneRefs(\"org/repo\", items)).Err == nil")
	}
	v2, err := jsonx.Parse(`{"status":"implemented","workspaceCleanupReady":true}`)
	if err != nil {
		t.Fatal(err)
	}
	items.Insert("org/repo#issue:2", v2)
	v3, err := ghbCloneRefs("org/repo", items)
	if err != nil {
		t.Fatal(err)
	}
	if len(v3) != 0 {
		t.Fatal("assert failed: len(v3) != 0")
	}
	v4, err := jsonx.Parse(`{"status":"closed","workspaceCleanupReady":true,"workspaceSessions":["review"]}`)
	if err != nil {
		t.Fatal(err)
	}
	items.Insert("org/repo#pr:3", v4)
	if rt.Try(ghbCloneRefs("org/repo", items)).Err == nil {
		t.Fatal("assert failed: rt.Try(ghbCloneRefs(\"org/repo\", items)).Err == nil")
	}
}
