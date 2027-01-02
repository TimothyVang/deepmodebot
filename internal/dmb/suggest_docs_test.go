package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_SuggestDocs_SuggestDocsRespectsCodeFencesClaimPrecedenceSafeSuffixesAndUncheckedTasks(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/README.md", "````\n100% accurate\n```\n- [ ] hidden item\n````\nNever fails closed\nAvoid zero bugs\n`always works`\nFully verified, never fails\n- [ ] Write docs\n- [ ] <to fill>\n[missing](guide.md?q=1#intro)"); err != nil {
		t.Fatal(err)
	}
	claims, links, tasks := suggestDocs(h, "/repo", []string{"README.md"}, rt.Set[string]{})
	if !(len(claims) == 1 && boardDisplay(claims[0], "match", "") == "never fails") {
		t.Fatal("assert failed: !(len(claims) == 1 && boardDisplay(claims[0], \"match\", \"\") == \"never fails\")")
	}
	v, _ := claims[0].Get("line")
	if rt.Or(v.AsInt(), 0) != 9 {
		t.Fatal("assert failed: rt.Or(v.AsInt(), 0) != 9")
	}
	if !(len(tasks) == 1 && boardDisplay(tasks[0], "task", "") == "Write docs") {
		t.Fatal("assert failed: !(len(tasks) == 1 && boardDisplay(tasks[0], \"task\", \"\") == \"Write docs\")")
	}
	if !(len(links) == 1 && boardDisplay(links[0], "target", "") == "guide.md") {
		t.Fatal("assert failed: !(len(links) == 1 && boardDisplay(links[0], \"target\", \"\") == \"guide.md\")")
	}
}

func Test_SuggestDocs_SuggestDocsAcceptsSiblingSkillLinksAndSkipsTemplateParentLinks(t *testing.T) {
	var skills rt.Set[string]
	skills.Insert("skills/a")
	skills.Insert("skills/b")
	bases := suggestDocBases("skills/a/references/doc.md", skills)
	var all rt.Set[string]
	all.Insert("skills/b/lib.md")
	if !suggestDocExists("lib.md", bases, all) {
		t.Fatal("assert failed: !suggestDocExists(\"lib.md\", bases, all)")
	}
	if suggestDocExists("../../../../lib.md", bases, all) {
		t.Fatal("assert failed: suggestDocExists(\"../../../../lib.md\", bases, all)")
	}
	rules := suggestDocRules()
	if suggestDocTarget("../guide.md", true, rules) != nil {
		t.Fatal("assert failed: suggestDocTarget(\"../guide.md\", true, rules) != nil")
	}
	if suggestDocTarget("https://example.org", false, rules) != nil {
		t.Fatal("assert failed: suggestDocTarget(\"https://example.org\", false, rules) != nil")
	}
	if suggestDocRoadmap("docs/CHANGELOG.md", "CHANGELOG.md") {
		t.Fatal("assert failed: suggestDocRoadmap(\"docs/CHANGELOG.md\", \"CHANGELOG.md\")")
	}
}
