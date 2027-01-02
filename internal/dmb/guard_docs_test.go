package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_GuardDocs_MarkdownGuardrailsPreserveProseLineNumbersAcrossFencesAndCode(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	text := "````md\n100% safe\n```\n[TODO]\n````\n`100% safe`\n100% accurate [images omitted]\n[FIXME]\n[TBD](https://example.org)"
	hits := guardDocs(h, "/repo", "README.md", text, []GuardRule{})
	if len(hits) != 3 {
		t.Fatal("assert failed: len(hits) != 3")
	}
	if !(hits[0].Rule == "ai001" && hits[0].Line == 7) {
		t.Fatal("assert failed: !(hits[0].Rule == \"ai001\" && hits[0].Line == 7)")
	}
	if !(hits[1].Rule == "ai003" && hits[1].Line == 7) {
		t.Fatal("assert failed: !(hits[1].Rule == \"ai003\" && hits[1].Line == 7)")
	}
	if !(hits[2].Rule == "ai081" && hits[2].Line == 8) {
		t.Fatal("assert failed: !(hits[2].Rule == \"ai081\" && hits[2].Line == 8)")
	}
	if len(guardDocs(h, "/repo", "fixtures/README.md", text, []GuardRule{})) != 0 {
		t.Fatal("assert failed: len(guardDocs(h, \"/repo\", \"fixtures/README.md\", text, []GuardRule{})) != 0")
	}
}

func Test_GuardDocs_PromptGuardrailsReportConflictingInstructionsAndPersonalPaths(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	text := "Always verify changes.\n- Try to report /home/runner/data\nC:\\Users\\custom-dev\\home\nNever verify changes."
	hits := guardDocs(h, "/repo", "skills/foo/SKILL.md", text, []GuardRule{})
	if len(hits) != 4 {
		t.Fatal("assert failed: len(hits) != 4")
	}
	if !(hits[0].Rule == "ai071" && hits[1].Rule == "ai074") {
		t.Fatal("assert failed: !(hits[0].Rule == \"ai071\" && hits[1].Rule == \"ai074\")")
	}
	if !(hits[2].Rule == "ai073" && hits[2].Line == 4 && hits[3].Rule == "ai076") {
		t.Fatal("assert failed: !(hits[2].Rule == \"ai073\" && hits[2].Line == 4 && hits[3].Rule == \"ai076\")")
	}
}

func Test_GuardDocs_GuardrailsDecodeRelativeLinksSkipImagesAndFlagRepositoryEscapes(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo/docs"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/docs/a b.md", "ok"); err != nil {
		t.Fatal(err)
	}
	text := "[ok](a%20b.md?version=1#x) ![image](missing.png) [bad](no.md) [outside](../../outside)"
	hits := guardDocs(h, "/repo", "docs/page.md", text, []GuardRule{})
	if len(hits) != 2 {
		t.Fatal("assert failed: len(hits) != 2")
	}
	if !(hits[0].Rule == "ai082" && hits[1].Rule == "ai067") {
		t.Fatal("assert failed: !(hits[0].Rule == \"ai082\" && hits[1].Rule == \"ai067\")")
	}
	if !(isJsoncPath(".vscode/settings.json") && isJsoncPath("tsconfig.prod.json")) {
		t.Fatal("assert failed: !(isJsoncPath(\".vscode/settings.json\") && isJsoncPath(\"tsconfig.prod.json\"))")
	}
	if isJsoncPath("config.json") {
		t.Fatal("assert failed: isJsoncPath(\"config.json\")")
	}
}

func Test_GuardDocs_PromptConflictsUseLexicalOrderAndTheFirstNegativeLineAfterProseFindings(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	text := `Never verify results.
Never check inputs.
Never check inputs.
Always verify results.
Always CHECK  inputs.
[FIXME]`
	hits := guardDocs(h, "/repo", "AGENTS.md", text, []GuardRule{})
	if !(len(hits) == 2 && hits[0].Rule == "ai081" && hits[0].Line == 6) {
		t.Fatal("assert failed: !(len(hits) == 2 && hits[0].Rule == \"ai081\" && hits[0].Line == 6)")
	}
	if !(hits[1].Rule == "ai073" && hits[1].Line == 2 && strings.Contains(hits[1].Message, "check inputs")) {
		t.Fatal("assert failed: !(hits[1].Rule == \"ai073\" && hits[1].Line == 2 && strings.Contains(hits[1].Message, \"check inputs\"))")
	}
	if len(guardDocs(h, "/repo", "docs/evidence/AGENTS.md", text, []GuardRule{})) != 0 {
		t.Fatal("assert failed: len(guardDocs(h, \"/repo\", \"docs/evidence/AGENTS.md\", text, []GuardRule{})) != 0")
	}
}

func Test_GuardDocs_CustomGuardrailsNeedABodyAndReplacementsWhileSpecsRequireNamedSections(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	path := ".deepmodebot/guardrails/check.md"
	front := "---\nname: check\n---\n"
	empty := guardDocs(h, "/repo", path, front, []GuardRule{})
	if !(len(empty) == 1 && empty[0].Rule == "ai076") {
		t.Fatal("assert failed: !(len(empty) == 1 && empty[0].Rule == \"ai076\")")
	}
	hits := guardDocs(h, "/repo", path, front+"- Avoid stale data.\n- Avoid errors, use checks instead.", []GuardRule{})
	if !(len(hits) == 1 && hits[0].Rule == "ai080" && hits[0].Line == 4) {
		t.Fatal("assert failed: !(len(hits) == 1 && hits[0].Rule == \"ai080\" && hits[0].Line == 4)")
	}
	spec := guardDocs(h, "/repo", "docs/specs/a.md", "Acceptance", []GuardRule{})
	if !(len(spec) == 1 && spec[0].Rule == "ai083") {
		t.Fatal("assert failed: !(len(spec) == 1 && spec[0].Rule == \"ai083\")")
	}
	for _, label := range []string{"Non-goals", "NON GOALS"} {
		if len(guardDocs(h, "/repo", "docs/specs/a.md", "Acceptance\n"+label, []GuardRule{})) != 0 {
			t.Fatal("assert failed: len(guardDocs(h, \"/repo\", \"docs/specs/a.md\", \"Acceptance\\n\" + label, []GuardRule{})) != 0")
		}
	}
}

func Test_GuardDocs_FencedExamplesRequireAMatchingBareMarkerAndSkillLinksRejectAnchors(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	text := "~~~md\n```\n~~~comment\n[TODO]\n~~~~\n[second](page.md#part)"
	hits := guardDocs(h, "/repo", "skills/demo/guide.md", text, []GuardRule{})
	if !(len(hits) == 1 && hits[0].Rule == "ai082" && hits[0].Line == 6) {
		t.Fatal("assert failed: !(len(hits) == 1 && hits[0].Rule == \"ai082\" && hits[0].Line == 6)")
	}
	if !strings.HasPrefix(hits[0].Message, "Anchor link") {
		t.Fatal("assert failed: !strings.HasPrefix(hits[0].Message, \"Anchor link\")")
	}
}
