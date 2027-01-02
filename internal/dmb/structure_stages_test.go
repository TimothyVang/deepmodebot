package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_StructureStages_StructureStagesGroupNumberedFoldersByContractAndUseNearestWorkspace(t *testing.T) {
	tree := StructureTree{
		Root:    "/repo",
		Staged:  false,
		Files:   []string{"flow/CONTEXT.md", "other/01_start/CONTEXT.md"},
		Folders: []string{"migrations/001_one", "migrations/02_extra", "flow/stages/02_end", "flow/stages/01_start", "other/01_start"},
	}
	groups := structureSequences(tree)
	if !(len(groups) == 2 && groups[0].Workspace == "flow" && groups[1].Workspace == "other") {
		t.Fatal("assert failed: !(len(groups) == 2 && groups[0].Workspace == \"flow\" && groups[1].Workspace == \"other\")")
	}
	if groups[0].Stages[0].B != "flow/stages/01_start" {
		t.Fatal("assert failed: groups[0].Stages[0].B != \"flow/stages/01_start\"")
	}
	if !(structureStageNumber("22_") == nil && structureStageNumber("001_step") == nil) {
		t.Fatal("assert failed: !(structureStageNumber(\"22_\") == nil && structureStageNumber(\"001_step\") == nil)")
	}
}

func Test_StructureStages_StructureStageContractsDistinguishFutureOutputsFromRequiredReferences(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo/stages/01_collect"); err != nil {
		t.Fatal(err)
	}
	tree := StructureTree{Root: "/repo", Staged: false, Files: []string{}, Folders: []string{"stages/01_collect"}}
	var issues []SlopFinding
	stageContract(h, tree, "", "stages/01_collect", "## Inputs\n- `output/pending.md`\n- Reference `output/required.md`\n## Process\nRead\n## Outputs\nSave\n## Check\nLooks good\n", 1000, &issues)
	if !(len(issues) == 2 && issues[0].Rule == "contract-check-vague") {
		t.Fatal("assert failed: !(len(issues) == 2 && issues[0].Rule == \"contract-check-vague\")")
	}
	if !(issues[1].Rule == "contract-input-missing" && issues[1].Line == 3) {
		t.Fatal("assert failed: !(issues[1].Rule == \"contract-input-missing\" && issues[1].Line == 3)")
	}
}

func Test_StructureStages_StructureStageVerdictsKeepTheFirstFailureAndIgnorePlaceholderOutputs(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Process = sys.SystemProcess()
	tree := StructureTree{Root: "/repo", Folders: []string{"stages/01_start", "stages/02_build", "stages/03_end"}}
	for _, path := range tree.Folders {
		if err := h.Fs.MakeDirAll("/repo/" + path + "/output"); err != nil {
			t.Fatal(err)
		}
	}
	if err := h.Fs.WriteText("/repo/stages/01_start/output/check.md", "fail: bad inputs\n"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/stages/02_build/output/.keep", ""); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/stages/02_build/output/check.md", "pass\n"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/stages/03_end/output/check.md", "fail:\n"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/stages/03_end/output/result.md", "draft"); err != nil {
		t.Fatal(err)
	}
	var issues []SlopFinding
	stageVerdicts(h, tree, structureSequences(tree)[0], &issues)
	if !(len(issues) == 2 && issues[0].Rule == "check-bypassed") {
		t.Fatal("assert failed: !(len(issues) == 2 && issues[0].Rule == \"check-bypassed\")")
	}
	if !(strings.Contains(issues[0].Message, "bad inputs") && issues[0].File == "stages/03_end/output") {
		t.Fatal("assert failed: !(strings.Contains(issues[0].Message, \"bad inputs\") && issues[0].File == \"stages/03_end/output\")")
	}
	if issues[1].Rule != "check-verdict-invalid" {
		t.Fatal("assert failed: issues[1].Rule != \"check-verdict-invalid\"")
	}
}
