package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_SetupInstructions_SetupPlansThreeInstructionsPreservesExternalImportsAndIsIdempotent(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo/.omp"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/repo/.deepmodebot"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/.deepmodebot/ci.yml", ""); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/.deepmodebot/policy.xml", "<structure required=\"true\" />"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/.deepmodebot/sim.json", "{}"); err != nil {
		t.Fatal(err)
	}
	examples := "User notes\r\n~~~md\r\n" + setupBegin + "\r\n" + agentsEnd + "\r\n~~~\r\n"
	old := setupWrap("obsolete")
	if err := h.Fs.WriteText("/repo/AGENTS.md", examples+old+"\nKeep\n"+old); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/CLAUDE.md", "@AGENTS.md  \nNotes\n"); err != nil {
		t.Fatal(err)
	}
	report := RepoAudit{StaticChecks: []string{"cargo check"}, TestChecks: []string{"cargo test"}, RuntimeVerify: []string{"verify"}}
	plan, err := setupPlanned(h, "/repo", report)
	if err != nil {
		t.Fatal(err)
	}
	if !(len(plan) == 3 && plan[0].Name == "AGENTS.md" && plan[2].Name == ".omp/RULES.md") {
		t.Fatal("assert failed: !(len(plan) == 3 && plan[0].Name == \"AGENTS.md\" && plan[2].Name == \".omp/RULES.md\")")
	}
	if !strings.HasPrefix(plan[0].Wanted, examples+setupBegin+"\n"+agentsFinishLine) {
		t.Fatal("assert failed: !strings.HasPrefix(plan[0].Wanted, examples + setupBegin + \"\\n\" + agentsFinishLine)")
	}
	if !(strings.HasSuffix(plan[0].Wanted, "\nKeep\n") && !strings.Contains(plan[0].Wanted, "obsolete")) {
		t.Fatal("assert failed: !(strings.HasSuffix(plan[0].Wanted, \"\\nKeep\\n\") && !strings.Contains(plan[0].Wanted, \"obsolete\"))")
	}
	if !(strings.Contains(plan[0].Wanted, "dmb ci run --cached") && strings.Contains(plan[0].Wanted, "dmb gate structure")) {
		t.Fatal("assert failed: !(strings.Contains(plan[0].Wanted, \"dmb ci run --cached\") && strings.Contains(plan[0].Wanted, \"dmb gate structure\"))")
	}
	if !(strings.Contains(plan[0].Wanted, "dmb memory recall") && strings.Contains(plan[0].Wanted, "`cargo check`")) {
		t.Fatal("assert failed: !(strings.Contains(plan[0].Wanted, \"dmb memory recall\") && strings.Contains(plan[0].Wanted, \"`cargo check`\"))")
	}
	if !(plan[1].Wanted == plan[1].Current && plan[1].Wanted == "@AGENTS.md  \nNotes\n") {
		t.Fatal("assert failed: !(plan[1].Wanted == plan[1].Current && plan[1].Wanted == \"@AGENTS.md  \\nNotes\\n\")")
	}
	if !(strings.Contains(plan[2].Wanted, "dmb sim propose") && strings.Contains(plan[2].Wanted, "Repo tests: `cargo test`.")) {
		t.Fatal("assert failed: !(strings.Contains(plan[2].Wanted, \"dmb sim propose\") && strings.Contains(plan[2].Wanted, \"Repo tests: `cargo test`.\"))")
	}
	for _, item := range plan {
		if err := h.Fs.WriteText(item.Path, item.Wanted); err != nil {
			t.Fatal(err)
		}
	}
	v, err := setupPlanned(h, "/repo", report)
	if err != nil {
		t.Fatal(err)
	}
	for _, item2 := range v {
		if item2.Current != item2.Wanted {
			t.Fatal("assert failed: item2.Current != item2.Wanted")
		}
	}
}

func Test_SetupInstructions_SetupUsesItsOwnGeneratedHeaderAndFrontendCommands(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	frontend := FrontendContext{HasFrontend: true, Design: new("DESIGN.md"), UxRules: new("docs/UX_RULES.md")}
	instructions := setupRepoBlock(h, RepoAudit{StaticChecks: []string{"make"}}, "/repo", frontend)
	if !(strings.Contains(instructions, "No separate test command") && strings.Contains(instructions, "dmb taste init")) {
		t.Fatal("assert failed: !(strings.Contains(instructions, \"No separate test command\") && strings.Contains(instructions, \"dmb taste init\"))")
	}
	if !(strings.Contains(instructions, "obey `DESIGN.md`") && strings.Contains(instructions, "docs/UX_RULES.md")) {
		t.Fatal("assert failed: !(strings.Contains(instructions, \"obey `DESIGN.md`\") && strings.Contains(instructions, \"docs/UX_RULES.md\"))")
	}
	if !(strings.Contains(instructions, "dmb gate ui --root . --fail-on-p1") && !strings.Contains(instructions, "dmb-gate")) {
		t.Fatal("assert failed: !(strings.Contains(instructions, \"dmb gate ui --root . --fail-on-p1\") && !strings.Contains(instructions, \"dmb-gate\"))")
	}
	block := setupWrap("@AGENTS.md")
	if block != setupBegin+"\n@AGENTS.md\n"+agentsEnd+"\n" {
		t.Fatal("assert failed: block != setupBegin + \"\\n@AGENTS.md\\n\" + agentsEnd + \"\\n\"")
	}
	if !(!setupExternalImport(block) && setupExternalImport(block+"@AGENTS.md\n")) {
		t.Fatal("assert failed: !(!setupExternalImport(block) && setupExternalImport(block + \"@AGENTS.md\\n\"))")
	}
	if !setupExternalImport(rt.Replace(block, "\n", "\r\n")) {
		t.Fatal("assert failed: !setupExternalImport(rt.Replace(block, \"\\n\", \"\\r\\n\"))")
	}
}

func Test_SetupInstructions_SetupRefusesUnmatchedMarkersAndSymlinkedInstructionDirectories(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/AGENTS.md", setupBegin); err != nil {
		t.Fatal(err)
	}
	if rt.Try(setupPlanned(h, "/repo", RepoAudit{})).Err == nil {
		t.Fatal("assert failed: rt.Try(setupPlanned(h, \"/repo\", RepoAudit{})).Err == nil")
	}
	if err := h.Fs.WriteText("/repo/AGENTS.md", ""); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/outside"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.Symlink("/outside", "/repo/.omp"); err != nil {
		t.Fatal(err)
	}
	if rt.Try(setupPlanned(h, "/repo", RepoAudit{})).Err == nil {
		t.Fatal("assert failed: rt.Try(setupPlanned(h, \"/repo\", RepoAudit{})).Err == nil")
	}
}
