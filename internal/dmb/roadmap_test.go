package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_Roadmap_RoadmapSortsOpenTasksAndPrefersSortedClosingPRLinksOverIssueAssignees(t *testing.T) {
	issues, err := jsonx.Decode[[]jsonx.Value](`[
        {"number":3,"title":"Review","assignees":[{"login":"dave"}]},
        {"number":4,"pull_request":null},
        {"number":1,"title":"Open  |\n task","labels":[{"name":"help wanted"},{"name":"help wanted"}],"assignees":[{"login":"BOB"}]},
        {"number":2,"title":"Claimed"}
    ]`)
	if err != nil {
		t.Fatal(err)
	}
	var comments rt.Map[int, []jsonx.Value]
	v, err := jsonx.Parse(`{"user":{"login":"bob"},"body":"<!-- deepmodebot:claim -->\nExpires: 2026-11-14"}`)
	if err != nil {
		t.Fatal(err)
	}
	comments.Insert(1, []jsonx.Value{v})
	v2, err := jsonx.Parse(`{"user":{"login":"alice"},"body":"<!-- deepmodebot:claim -->\nPlan: fix\nFiles: src/x.rs\nExpires: 2026-11-25"}`)
	if err != nil {
		t.Fatal(err)
	}
	comments.Insert(2, []jsonx.Value{v2})
	pulls, err := jsonx.Decode[[]jsonx.Value](`[
        {"number":42,"body":"Closes #3, resolves acme/demo#3","html_url":"pr42","user":{"login":"carol"}},
        {"number":15,"body":"FIXED #3","html_url":"pr15"}
    ]`)
	if err != nil {
		t.Fatal(err)
	}
	rows := roadmapRows("acme/demo", issues, comments, pulls, "2026-11-15")
	if !(len(rows) == 3 && rows[0].Section == "open" && rows[1].Section == "claimed" && rows[2].Section == "review") {
		t.Fatal("assert failed: !(len(rows) == 3 && rows[0].Section == \"open\" && rows[1].Section == \"claimed\" && rows[2].Section == \"review\")")
	}
	md := roadmapRender("acme/demo", rows)
	if !strings.Contains(md, "| [#1](https://github.com/acme/demo/issues/1) | Open \\| task | `help wanted` | - | - |") {
		t.Fatal("assert failed: !strings.Contains(md, \"| [#1](https://github.com/acme/demo/issues/1) | Open \\\\| task | `help wanted` | - | - |\")")
	}
	if !strings.Contains(md, "| Claimed | - | @alice | `src/x.rs` |") {
		t.Fatal("assert failed: !strings.Contains(md, \"| Claimed | - | @alice | `src/x.rs` |\")")
	}
	if !strings.HasSuffix(md, "| Review | - | [#15](pr15), [#42](pr42) by @carol | - |\n") {
		t.Fatal("assert failed: !strings.HasSuffix(md, \"| Review | - | [#15](pr15), [#42](pr42) by @carol | - |\\n\")")
	}
	if !(!strings.Contains(md, "@dave") && !strings.Contains(md, "@BOB")) {
		t.Fatal("assert failed: !(!strings.Contains(md, \"@dave\") && !strings.Contains(md, \"@BOB\"))")
	}
}

func Test_Roadmap_RoadmapPreservesLiteralCodexSyntaxAndExactlyOneTrailingNewline(t *testing.T) {
	empty := roadmapRender("acme/demo", []RoadmapRow{})
	if !strings.Contains(empty, "`$deepmodebot:contribute`") {
		t.Fatal("assert failed: !strings.Contains(empty, \"`$deepmodebot:contribute`\")")
	}
	if !strings.HasSuffix(empty, `## Open to claim

_None._

## Claimed

_None._

## In review

_None._
`) {
		t.Fatal("assert failed: !strings.HasSuffix(empty, `## Open to claim\n\n_None._\n\n## Claimed\n\n_None._\n\n## In review\n\n_None._\n`)")
	}
	if roadmapCode([]string{"a`b|c"}, true) != "`ab\\|c`" {
		t.Fatal("assert failed: roadmapCode([]string{\"a`b|c\"}, true) != \"`ab\\\\|c`\"")
	}
	h := &Host{}
	h.Fs = sys.NewMemFs()
	path := "/.scratch/docs/ROADMAP.md"
	if err := roadmapSave(h, path, empty); err != nil {
		t.Fatal(err)
	}
	v, err := h.Fs.ReadText(path)
	if err != nil {
		t.Fatal(err)
	}
	if v != empty {
		t.Fatal("assert failed: v != empty")
	}
}

func Test_Roadmap_RoadmapArgumentsValidateRepositoryAndExplicitDateBeforeRemoteRequests(t *testing.T) {
	h := &Host{}
	h.Clock = sys.FixedClock()
	opts, err := roadmapOptions(h, []string{"--repo", "acme/demo", "--check", "--today", "2024-02-29"})
	if err != nil {
		t.Fatal(err)
	}
	if !(opts.Check && opts.Path == "ROADMAP.md" && opts.Today == "2024-02-29") {
		t.Fatal("assert failed: !(opts.Check && opts.Path == \"ROADMAP.md\" && opts.Today == \"2024-02-29\")")
	}
	if rt.Try(roadmapOptions(h, []string{"--repo", "acme/demo", "--today", "2026-02-29"})).Err == nil {
		t.Fatal("assert failed: rt.Try(roadmapOptions(h, []string{\"--repo\", \"acme/demo\", \"--today\", \"2026-02-29\"})).Err == nil")
	}
	if rt.Try(roadmapOptions(h, []string{"--repo", "invalid"})).Err == nil {
		t.Fatal("assert failed: rt.Try(roadmapOptions(h, []string{\"--repo\", \"invalid\"})).Err == nil")
	}
	if rt.Try(roadmapOptions(h, []string{"--out"})).Err == nil {
		t.Fatal("assert failed: rt.Try(roadmapOptions(h, []string{\"--out\"})).Err == nil")
	}
}
