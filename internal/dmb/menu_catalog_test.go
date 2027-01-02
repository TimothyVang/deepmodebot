package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_MenuCatalog_MenuSummaryHandlesQuotedAndMultilineFrontMatterAndHeadings(t *testing.T) {
	if menuSummary("---\ndescription: 'a summary'\n---\nbody") != "a summary" {
		t.Fatal("assert failed: menuSummary(\"---\\ndescription: 'a summary'\\n---\\nbody\") != \"a summary\"")
	}
	if menuSummary("---\r\ndescription: >-\r\n  first\r\n  second\r\nname: another\r\n---") != "first second" {
		t.Fatal("assert failed: menuSummary(\"---\\r\\ndescription: >-\\r\\n  first\\r\\n  second\\r\\nname: another\\r\\n---\") != \"first second\"")
	}
	if menuSummary(`---
name: other
---
# Title

Summary`) != "Summary" {
		t.Fatal("assert failed: menuSummary(`---\nname: other\n---\n# Title\n\nSummary`) != \"Summary\"")
	}
	if menuSummary("# Title\n\n---") != "" {
		t.Fatal("assert failed: menuSummary(\"# Title\\n\\n---\") != \"\"")
	}
}

func Test_MenuCatalog_FullMenuKeepsSameNameRoutesInSeparateSectionsAndSelectsALocalMode(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	base := "/skills/deepmodebot"
	h.Env.Set("DEEPMODEBOT_SKILL_DIR", base)
	for _, kind := range []string{"playbooks", "techniques"} {
		if err := h.Fs.MakeDirAll(base + "/references/" + kind); err != nil {
			t.Fatal(err)
		}
		if err := h.Fs.WriteText(base+"/references/"+kind+"/flows.md", kind); err != nil {
			t.Fatal(err)
		}
	}
	if err := h.Fs.WriteText(base+"/references/flows.md", "Reference"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(base+"/SKILL.md", "Main"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/skills/tools"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/skills/tools/SKILL.md", "Tools"); err != nil {
		t.Fatal(err)
	}
	catalog := menuCatalog(h, "")
	v, ok := catalog.Playbooks.Get("flows")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if v.Summary != "playbooks" {
		t.Fatal("assert failed: v.Summary != \"playbooks\"")
	}
	v2, ok2 := catalog.TechniqueEntries.Get("flows")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if v2.Summary != "techniques" {
		t.Fatal("assert failed: v2.Summary != \"techniques\"")
	}
	v3, ok3 := catalog.ReferenceEntries.Get("flows")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if v3.Summary != "Reference" {
		t.Fatal("assert failed: v3.Summary != \"Reference\"")
	}
	v4, ok4 := catalog.Modes.Get("flows")
	if !ok4 {
		t.Fatal(rt.NotFound{})
	}
	if v4.Kind != "reference" {
		t.Fatal("assert failed: v4.Kind != \"reference\"")
	}
	v5, ok5 := catalog.Skills.Get("skill://tools")
	if !ok5 {
		t.Fatal(rt.NotFound{})
	}
	if v5.Summary != "Tools" {
		t.Fatal("assert failed: v5.Summary != \"Tools\"")
	}
}
