package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_GithubCleanup_GitHubBotCleanupDefaultsToPreviewAndNeverTreatsAnIncompleteFilterAsApply(t *testing.T) {
	v, err := ghbCleanupOptions([]string{})
	if err != nil {
		t.Fatal(err)
	}
	if v.Apply {
		t.Fatal("assert failed: v.Apply")
	}
	if rt.Try(ghbCleanupOptions([]string{"--repo", "--apply"})).Err == nil {
		t.Fatal("assert failed: rt.Try(ghbCleanupOptions([]string{\"--repo\", \"--apply\"})).Err == nil")
	}
	opts, err := ghbCleanupOptions([]string{"--repo", "org/project", "--json"})
	if err != nil {
		t.Fatal(err)
	}
	if !(opts.JSON && !opts.Apply && rt.Equal(opts.Repo, new("org/project"))) {
		t.Fatal("assert failed: !(opts.JSON && !opts.Apply && rt.Equal(opts.Repo, new(\"org/project\")))")
	}
	if ghbCleanupRender([]GhbCleanupRow{}, true) != "[]" {
		t.Fatal("assert failed: ghbCleanupRender([]GhbCleanupRow{}, true) != \"[]\"")
	}
	rows := []GhbCleanupRow{GhbCleanupRow{Reason: "waiting", Action: "retain"}}
	parsed, err := jsonx.Parse(ghbCleanupRender(rows, true))
	if err != nil {
		t.Fatal(err)
	}
	v2, err := jsonx.Parse(`[{"action":"retain","reason":"waiting"}]`)
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(parsed, v2) {
		t.Fatal("assert failed: !rt.Equal(parsed, v2)")
	}
}
