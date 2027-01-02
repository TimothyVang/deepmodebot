package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_Overlap_OverlapCommandExcludesTheSubjectAndSelectedIssuesAndEscapesMarkdown(t *testing.T) {
	opts := overlapOptions([]string{"comment", "--repo", "org/repo", "--pr", "#1", "--exclude-issue", "#30", "--json"})
	prs := []OverlapPr{OverlapPr{Number: 1, Files: []string{"src/a"}}, OverlapPr{Number: 2, Title: " A |  title\n <b> ", Files: []string{"src/a", "src/b"}}}
	claims := []OverlapIssue{OverlapIssue{
		Issue:   30,
		Files:   []string{"src/"},
		Author:  "Bob",
		Plan:    "",
		Title:   "",
		URL:     "",
		Expires: "2030-04-01",
		Kind:    "comment",
	}}
	hits := overlapHits(opts, prs, claims, opts.Pr)
	if !(opts.JSON && len(hits) == 1 && hits[0].Number == 2 && rt.Equal(hits[0].Overlapping, []string{"src/a"})) {
		t.Fatal("assert failed: !(opts.JSON && len(hits) == 1 && hits[0].Number == 2 && rt.Equal(hits[0].Overlapping, []string{\"src/a\"}))")
	}
	text := overlapComment(1, hits)
	if !(strings.HasPrefix(text, overlapMarker) && strings.Contains(text, "A \\| title &lt;b&gt;")) {
		t.Fatal("assert failed: !(strings.HasPrefix(text, overlapMarker) && strings.Contains(text, \"A \\\\| title &lt;b&gt;\"))")
	}
	if !strings.Contains(overlapComment(1, []OverlapHit{}), "No overlap now") {
		t.Fatal("assert failed: !strings.Contains(overlapComment(1, []OverlapHit{}), \"No overlap now\")")
	}
	v, err := jsonx.Parse(`{"body":"<!-- deepmodebot:overlap -->","id":5}`)
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(overlapExisting([]jsonx.Value{v}), new(5)) {
		t.Fatal("assert failed: !rt.Equal(overlapExisting([]jsonx.Value{v}), new(5))")
	}
}
