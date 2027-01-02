package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_GateSkills_SkillCheckValidatesScriptsSiblingTargetsAndNestedReferenceMarkdown(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Tasks = rt.Tasks(1)
	dir := "/repo/plugins/deepmodebot/skills/demo"
	if err := h.Fs.MakeDirAll(dir + "/references/deep"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/repo/plugins/deepmodebot/skills/other"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(dir+"/SKILL.md", "---\r\nname: demo\r\ndescription: desc\r\n---\n`scripts/no.py` `scripts/no.py` `python -B \"<this skill>/assets/no.py\"` `skill://other` `skill://other/missing` `skill://<name>` `skill://ghost`"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(dir+"/references/deep/ref.md", "See `./references/missing.md`."); err != nil {
		t.Fatal(err)
	}
	if len(gateSkillDirs(h, "/repo", []string{})) != 2 {
		t.Fatal("assert failed: len(gateSkillDirs(h, \"/repo\", []string{})) != 2")
	}
	problems := gateSkillProblems(h, gateSkillDirs(h, "/repo", []string{"plugins/deepmodebot/skills/demo"}))
	if len(problems) != 5 {
		t.Fatal("assert failed: len(problems) != 5")
	}
	if !(strings.Contains(problems[0], "scripts/no.py") && strings.Contains(problems[1], "assets/no.py")) {
		t.Fatal("assert failed: !(strings.Contains(problems[0], \"scripts/no.py\") && strings.Contains(problems[1], \"assets/no.py\"))")
	}
	if !(strings.Contains(problems[2], "missing sibling target") && strings.Contains(problems[3], "unknown sibling skill")) {
		t.Fatal("assert failed: !(strings.Contains(problems[2], \"missing sibling target\") && strings.Contains(problems[3], \"unknown sibling skill\"))")
	}
	if !strings.Contains(problems[4], "references/deep/ref.md") {
		t.Fatal("assert failed: !strings.Contains(problems[4], \"references/deep/ref.md\")")
	}
}

func Test_GateSkills_SkillCheckRejectsBadFlagsEmptyScopesAndMalformedFrontmatter(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Stdio = sys.NullStdio()
	h.Tasks = rt.Tasks(1)
	v, err := gateSkills(h, []string{"--root"})
	if err != nil {
		t.Fatal(err)
	}
	if v != 2 {
		t.Fatal("assert failed: v != 2")
	}
	v2, err := gateSkills(h, []string{"--bad"})
	if err != nil {
		t.Fatal(err)
	}
	if v2 != 2 {
		t.Fatal("assert failed: v2 != 2")
	}
	v3, err := gateSkills(h, []string{"--root", "/missing", "--json"})
	if err != nil {
		t.Fatal(err)
	}
	if v3 != 1 {
		t.Fatal("assert failed: v3 != 1")
	}
	if err := h.Fs.MakeDirAll("/demo"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/demo/SKILL.md", "---\nname: demo\n---\n"); err != nil {
		t.Fatal(err)
	}
	problems := checkOneSkill(h, "/demo", rt.Set[string]{})
	if !(len(problems) == 1 && strings.Contains(problems[0], "description:")) {
		t.Fatal("assert failed: !(len(problems) == 1 && strings.Contains(problems[0], \"description:\"))")
	}
	if err := h.Fs.WriteText("/demo/SKILL.md", `---
name: demo
description: good
---
`); err != nil {
		t.Fatal(err)
	}
	v4, err := gateSkills(h, []string{"--root", "/", "demo"})
	if err != nil {
		t.Fatal(err)
	}
	if v4 != 0 {
		t.Fatal("assert failed: v4 != 0")
	}
}
