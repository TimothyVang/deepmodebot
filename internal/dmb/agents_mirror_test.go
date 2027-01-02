package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_AgentsMirror_AgentsMirrorsNestedBinaryFilesRemovesStaleFilesAndPreservesIndependentSkills(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	src := "/repo/.omp/skills/verify-demo"
	dst := "/repo/.agents/skills/verify-demo"
	if err := h.Fs.MakeDirAll(src + "/features"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.Write(src+"/features/a.bin", []byte{255, 0, 19}); err != nil {
		t.Fatal(err)
	}
	v, err := agentsPlanSkillMirrors(h, "/repo")
	if err != nil {
		t.Fatal(err)
	}
	if len(v) != 0 {
		t.Fatal("assert failed: len(v) != 0")
	}
	if err := h.Fs.MakeDirAll(dst + "/features"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.Write(dst+"/features/a.bin", []byte{255, 0, 20}); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(dst+"/stale.md", "extra"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/repo/.agents/skills/verify-ghost"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/.agents/skills/verify-ghost/SKILL.md", "orphan"); err != nil {
		t.Fatal(err)
	}
	if len(agentsMirrorIssues(h, "/repo")) != 2 {
		t.Fatal("assert failed: len(agentsMirrorIssues(h, \"/repo\")) != 2")
	}
	if err := h.Fs.MakeDirAll("/repo/.omp/skills/verify-new"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/.omp/skills/verify-new/SKILL.md", "new"); err != nil {
		t.Fatal(err)
	}
	issues := agentsMirrorIssues(h, "/repo")
	if len(issues) != 3 {
		t.Fatal("assert failed: len(issues) != 3")
	}
	if !strings.Contains(issues[0], "2 file(s): features/a.bin, stale.md") {
		t.Fatal("assert failed: !strings.Contains(issues[0], \"2 file(s): features/a.bin, stale.md\")")
	}
	if !(strings.Contains(issues[1], "verify-new") && strings.Contains(issues[2], "verify-ghost")) {
		t.Fatal("assert failed: !(strings.Contains(issues[1], \"verify-new\") && strings.Contains(issues[2], \"verify-ghost\"))")
	}
	ops, err := agentsPlanSkillMirrors(h, "/repo")
	if err != nil {
		t.Fatal(err)
	}
	if len(ops) != 3 {
		t.Fatal("assert failed: len(ops) != 3")
	}
	dry, err := agentsExecuteSkillMirrors(h, ops, true)
	if err != nil {
		t.Fatal(err)
	}
	if dry[0].Status != "would change" {
		t.Fatal("assert failed: dry[0].Status != \"would change\"")
	}
	v2, err := h.Fs.Exists(dst + "/stale.md")
	if err != nil {
		t.Fatal(err)
	}
	if !v2 {
		t.Fatal("assert failed: !v2")
	}
	if agentsSameFile(h, src+"/features/a.bin", dst+"/features/a.bin") {
		t.Fatal("assert failed: agentsSameFile(h, src + \"/features/a.bin\", dst + \"/features/a.bin\")")
	}
	applied, err := agentsExecuteSkillMirrors(h, ops, false)
	if err != nil {
		t.Fatal(err)
	}
	if !(applied[0].Status == "written" && applied[1].Status == "removed") {
		t.Fatal("assert failed: !(applied[0].Status == \"written\" && applied[1].Status == \"removed\")")
	}
	v3, err := h.Fs.Exists(dst + "/stale.md")
	if err != nil {
		t.Fatal(err)
	}
	if v3 {
		t.Fatal("assert failed: v3")
	}
	v4, err := h.Fs.ReadText("/repo/.agents/skills/verify-new/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	if v4 != "new" {
		t.Fatal("assert failed: v4 != \"new\"")
	}
	v5, err := h.Fs.ReadText("/repo/.agents/skills/verify-ghost/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	if v5 != "orphan" {
		t.Fatal("assert failed: v5 != \"orphan\"")
	}
	v6, err := agentsPlanSkillMirrors(h, "/repo")
	if err != nil {
		t.Fatal(err)
	}
	if len(v6) != 0 {
		t.Fatal("assert failed: len(v6) != 0")
	}
	if len(agentsMirrorIssues(h, "/repo")) != 1 {
		t.Fatal("assert failed: len(agentsMirrorIssues(h, \"/repo\")) != 1")
	}
}

func Test_AgentsMirror_AgentsRejectsAMirrorLinkIntroducedBeforeOrAfterPlanning(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo/.omp/skills/verify-demo"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/.omp/skills/verify-demo/SKILL.md", "new"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/repo/.agents/skills"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/outside"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/outside/SKILL.md", "old"); err != nil {
		t.Fatal(err)
	}
	ops, err := agentsPlanSkillMirrors(h, "/repo")
	if err != nil {
		t.Fatal(err)
	}
	if len(ops) != 1 {
		t.Fatal("assert failed: len(ops) != 1")
	}
	if err := h.Fs.Symlink("/outside", "/repo/.agents/skills/verify-demo"); err != nil {
		t.Fatal(err)
	}
	if rt.Try(agentsPlanSkillMirrors(h, "/repo")).Err == nil {
		t.Fatal("assert failed: rt.Try(agentsPlanSkillMirrors(h, \"/repo\")).Err == nil")
	}
	if rt.Try(agentsExecuteSkillMirrors(h, ops, false)).Err == nil {
		t.Fatal("assert failed: rt.Try(agentsExecuteSkillMirrors(h, ops, false)).Err == nil")
	}
	v, err := h.Fs.ReadText("/outside/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	if v != "old" {
		t.Fatal("assert failed: v != \"old\"")
	}
}
