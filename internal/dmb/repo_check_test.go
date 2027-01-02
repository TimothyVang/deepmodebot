package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_RepoCheck_RepositoryCheckComparesGoSourcesWithTheInspectedReleaseAndUsesItsActiveHook(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo/internal/dmb"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/repo/prebuilt"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/repo/plugins/deepmodebot/commands"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/plugins/deepmodebot/commands/review.md", ""); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/package.json", `{"version":"1.2.3"}`); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/internal/dmb/version.go", "const dmbVersion = \"1.2.3\""); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/internal/dmb/hook_agy_session.go", `active := compileRule("^\\s*/(?:deepmodebot:)?(?:review|go)\\b")`); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/prebuilt/manifest.json", `{"runtime":"go","version":"1.2.3"}`); err != nil {
		t.Fatal(err)
	}
	report := RepoCheck{Root: "/repo"}
	repoCommands(h, &report)
	repoRuntimeVersions(h, &report)
	if len(report.Problems) != 0 {
		t.Fatal("assert failed: len(report.Problems) != 0")
	}
	if err := h.Fs.WriteText("/repo/internal/dmb/version.go", "const dmbVersion = \"1.2.4\""); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/plugins/deepmodebot/commands/missing.md", ""); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/prebuilt/manifest.json", `{"version":"1.2.2"}`); err != nil {
		t.Fatal(err)
	}
	repoCommands(h, &report)
	repoRuntimeVersions(h, &report)
	if len(report.Problems) != 4 {
		t.Fatal("assert failed: len(report.Problems) != 4")
	}
	if !strings.Contains(report.Problems[0], "/missing") {
		t.Fatal("assert failed: !strings.Contains(report.Problems[0], \"/missing\")")
	}
	if !strings.Contains(report.Problems[1], "1.2.4") {
		t.Fatal("assert failed: !strings.Contains(report.Problems[1], \"1.2.4\")")
	}
}

func Test_RepoCheck_ReferenceValidationReportsStaleCountsMissingCriteriaAndIncompleteCatalogEntriesInOrder(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	dir := "/repo/" + repoSkill + "/references"
	for _, name := range []string{"playbooks", "principles", "techniques"} {
		if err := h.Fs.MakeDirAll(dir + "/" + name); err != nil {
			t.Fatal(err)
		}
	}
	if err := h.Fs.WriteText("/repo/README.md", "1 playbooks, 1 principles and 0 techniques"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(dir+"/playbooks/start.md", "Done when ready"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(dir+"/principles/focus.md", "Overview"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(dir+"/techniques/step.md", "Overview"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(dir+"/catalog.md", "start.md and `focus`"); err != nil {
		t.Fatal(err)
	}
	report := RepoCheck{Root: "/repo"}
	repoReferences(h, &report)
	if len(report.Problems) != 3 {
		t.Fatal("assert failed: len(report.Problems) != 3")
	}
	if !strings.Contains(report.Problems[0], "folders hold (1, 1, 1)") {
		t.Fatal("assert failed: !strings.Contains(report.Problems[0], \"folders hold (1, 1, 1)\")")
	}
	if !strings.Contains(report.Problems[1], "techniques/step.md: no 'Done when'") {
		t.Fatal("assert failed: !strings.Contains(report.Problems[1], \"techniques/step.md: no 'Done when'\")")
	}
	if !strings.Contains(report.Problems[2], "missing entry for techniques/step.md") {
		t.Fatal("assert failed: !strings.Contains(report.Problems[2], \"missing entry for techniques/step.md\")")
	}
	if err := h.Fs.WriteText("/repo/README.md", "1 playbooks, 1 principles and 1 techniques"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(dir+"/techniques/step.md", "Done when ready"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(dir+"/catalog.md", "start.md and `focus` and step.md"); err != nil {
		t.Fatal(err)
	}
	fixed := RepoCheck{Root: "/repo"}
	repoReferences(h, &fixed)
	if len(fixed.Problems) != 0 {
		t.Fatal("assert failed: len(fixed.Problems) != 0")
	}
}

func Test_RepoCheck_RepositoryCheckEnforcesMarketplaceVersionSyncAndPluginManifestIntegrity(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo/.agents/plugins"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/repo/plugins/demo/.codex-plugin"); err != nil {
		t.Fatal(err)
	}
	market := "/repo/.agents/plugins/marketplace.json"
	manifest := "/repo/plugins/demo/.codex-plugin/plugin.json"
	if err := h.Fs.WriteText(market, `{"metadata":{"version":"1"},"plugins":[{"name":"demo","version":"1","source":{"path":"plugins/demo"}}]}`); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(manifest, `{"name":"demo","description":"sample","version":"1"}`); err != nil {
		t.Fatal(err)
	}
	if !repoCheck(h, "/repo", false, 0).OK {
		t.Fatal("assert failed: !repoCheck(h, \"/repo\", false, 0).OK")
	}
	if err := h.Fs.WriteText(market, `{"metadata":{"version":"1"},"plugins":[{"name":"demo","version":"2","source":"missing","policy":{"authentication":"NONE"}}]}`); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(manifest, `{"name":"Demo","version":"3","logo":"missing.svg"}`); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/plugins/demo/hooks.json", `{"start":"bad"}`); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/plugins/demo/mcp_config.json", "{\"mcpServers\":[]}"); err != nil {
		t.Fatal(err)
	}
	report := repoCheck(h, "/repo", false, 0)
	if !(!report.OK && len(report.Problems) == 8) {
		t.Fatal("assert failed: !(!report.OK && len(report.Problems) == 8)")
	}
	if !strings.HasSuffix(report.Problems[0], "source missing is missing") {
		t.Fatal("assert failed: !strings.HasSuffix(report.Problems[0], \"source missing is missing\")")
	}
	if !strings.Contains(report.Problems[1], "policy.authentication") {
		t.Fatal("assert failed: !strings.Contains(report.Problems[1], \"policy.authentication\")")
	}
	if !strings.Contains(report.Problems[7], "version mismatch across manifests") {
		t.Fatal("assert failed: !strings.Contains(report.Problems[7], \"version mismatch across manifests\")")
	}
}

func Test_RepoCheck_RepositoryCheckScansSkillReferencesAndNamesButIgnoresEvidenceLegalNoticesBinaryAndScratch(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	dir := "/repo/plugins/demo/skills/demo"
	if err := h.Fs.MakeDirAll(dir); err != nil {
		t.Fatal(err)
	}
	skill := `---
name: demo
description: demo skill
---
# Demo
`
	if err := h.Fs.WriteText(dir+"/SKILL.md", skill); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/repo/.scratch"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/repo/docs/evidence"); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"LICENSE.md", ".scratch/skip.md", "docs/evidence/run.md"} {
		if err := h.Fs.WriteText("/repo/"+path, repoReviewTool+"\n"); err != nil {
			t.Fatal(err)
		}
	}
	if err := h.Fs.WriteText("/repo/sample.bin", "\x00"+repoReviewTool); err != nil {
		t.Fatal(err)
	}
	if !repoCheck(h, "/repo", false, 0).OK {
		t.Fatal("assert failed: !repoCheck(h, \"/repo\", false, 0).OK")
	}
	if err := h.Fs.WriteText(dir+"/SKILL.md", skill+"references/gone.md and main.md#help\n"); err != nil {
		t.Fatal(err)
	}
	review := rt.AsciiLower(repoReviewTool)
	if err := h.Fs.WriteText("/repo/note.md", "mentions "+review+" here\n"); err != nil {
		t.Fatal(err)
	}
	report := repoCheck(h, "/repo", false, 0)
	if report.OK {
		t.Fatal("assert failed: report.OK")
	}
	problems := strings.Join(report.Problems, "\n")
	if !strings.Contains(problems, "broken link references/gone.md") {
		t.Fatal("assert failed: !strings.Contains(problems, \"broken link references/gone.md\")")
	}
	if !strings.Contains(problems, "anchor link main.md#help") {
		t.Fatal("assert failed: !strings.Contains(problems, \"anchor link main.md#help\")")
	}
	if !strings.Contains(problems, "note.md:1: banned name \""+review+"\"") {
		t.Fatal("assert failed: !strings.Contains(problems, \"note.md:1: banned name \\\"\" + review + \"\\\"\")")
	}
}

func Test_RepoCheck_RepositoryCheckRepairsStaleEmbeddedFilesAtomicallyAndLeavesMissingAndExternalSourcesUntouched(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo/docs"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/repo/brand"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/brand/brand.json", `{"repo":"/org/demo/"}`); err != nil {
		t.Fatal(err)
	}
	path := "/repo/docs/llms-full.txt"
	head := `Full docs

---

Source: https://github.com/org/demo/blob/main/`
	if err := h.Fs.WriteText(path, head+"README.md\n\nold\n"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/README.md", "new\r\nbody  \n"); err != nil {
		t.Fatal(err)
	}
	if repoCheck(h, "/repo", false, 0).OK {
		t.Fatal("assert failed: repoCheck(h, \"/repo\", false, 0).OK")
	}
	report := repoCheck(h, "/repo", true, 0)
	if !(report.OK && len(report.Fixed) == 1 && report.Fixed[0] == "docs/llms-full.txt") {
		t.Fatal("assert failed: !(report.OK && len(report.Fixed) == 1 && report.Fixed[0] == \"docs/llms-full.txt\")")
	}
	v, err := h.Fs.ReadText(path)
	if err != nil {
		t.Fatal(err)
	}
	if v != head+`README.md

new
body
` {
		t.Fatal("assert failed: v != head + `README.md\n\nnew\nbody\n`")
	}
	if len(repoCheck(h, "/repo", true, 0).Fixed) != 0 {
		t.Fatal("assert failed: len(repoCheck(h, \"/repo\", true, 0).Fixed) != 0")
	}
	if err := h.Fs.WriteText("/external", "outside"); err != nil {
		t.Fatal(err)
	}
	for _, source := range []string{"missing", "../external"} {
		stale := head + source + "\n\nkeep\n"
		if err := h.Fs.WriteText(path, stale); err != nil {
			t.Fatal(err)
		}
		rejected := repoCheck(h, "/repo", true, 0)
		if !(!rejected.OK && len(rejected.Fixed) == 0) {
			t.Fatal("assert failed: !(!rejected.OK && len(rejected.Fixed) == 0)")
		}
		v2, err := h.Fs.ReadText(path)
		if err != nil {
			t.Fatal(err)
		}
		if v2 != stale {
			t.Fatal("assert failed: v2 != stale")
		}
	}
}

func Test_RepoCheck_RepositoryCheckComparesDocumentationCountsActivationRoutesAndLibraryFreshness(t *testing.T) {
	if !rt.Equal(repoReadmeCounts("2 playbooks, 0 principles and 1 techniques"), new("(2, 0, 1)")) {
		t.Fatal("assert failed: !rt.Equal(repoReadmeCounts(\"2 playbooks, 0 principles and 1 techniques\"), new(\"(2, 0, 1)\"))")
	}
	if !repoSlashes(`const SLASH_COMMANDS = [
"/review", "/plan"
];`).Has("/plan") {
		t.Fatal("assert failed: !repoSlashes(`const SLASH_COMMANDS = [\n\"/review\", \"/plan\"\n];`).Has(\"/plan\")")
	}
	if !repoSlashes("activation: Regex::new(r\"(?:deepmodebot:)?(?:review|go)\")").Has("/review") {
		t.Fatal("assert failed: !repoSlashes(\"activation: Regex::new(r\\\"(?:deepmodebot:)?(?:review|go)\\\")\").Has(\"/review\")")
	}
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo/plugins/deepmodebot/skills/frontend-ui"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/plugins/deepmodebot/skills/frontend-ui/SKILL.md", `---
metadata:
  as-of: "2025-01-01"
---
`); err != nil {
		t.Fatal(err)
	}
	report := RepoCheck{Root: "/repo"}
	v, err := rt.ParseTime("2025-01-01T00:00:00Z")
	if err != nil {
		t.Fatal(err)
	}
	base := v.Ns / 86400000000000
	repoLibrary(h, base+120, &report)
	if !(len(report.Problems) == 0 && len(report.Notes) == 0) {
		t.Fatal("assert failed: !(len(report.Problems) == 0 && len(report.Notes) == 0)")
	}
	repoLibrary(h, base+121, &report)
	if len(report.Notes) != 1 {
		t.Fatal("assert failed: len(report.Notes) != 1")
	}
}
