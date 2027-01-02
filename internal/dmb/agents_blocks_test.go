package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_AgentsBlocks_ManagedInstructionsPreserveBodyIndentationAndExactlyOneTrailingNewline(t *testing.T) {
	if agentsWrapBlock("  hello猫 \t\r\n") != agentsBegin+"\n  hello猫\n"+agentsEnd+"\n" {
		t.Fatal("assert failed: agentsWrapBlock(\"  hello猫 \\t\\r\\n\") != agentsBegin + \"\\n  hello猫\\n\" + agentsEnd + \"\\n\"")
	}
	if !strings.HasPrefix(agentsFinishLine, "## Finish line\n\n1.") {
		t.Fatal("assert failed: !strings.HasPrefix(agentsFinishLine, \"## Finish line\\n\\n1.\")")
	}
	if !strings.HasSuffix(agentsFinishLine, "not done.\n") {
		t.Fatal("assert failed: !strings.HasSuffix(agentsFinishLine, \"not done.\\n\")")
	}
}

func Test_AgentsBlocks_AgentInstructionsReflectRealProjectPolicyChecksAndFrontendPrecedence(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo/.deepmodebot"); err != nil {
		t.Fatal(err)
	}
	report := RepoAudit{StaticChecks: []string{"blood check", "blood lint"}}
	base := agentsRepoBlock(h, report, "/repo")
	if !strings.HasPrefix(base, agentsFinishLine+"\n## Checks\n\n- Checks, after every edit") {
		t.Fatal("assert failed: !strings.HasPrefix(base, agentsFinishLine + \"\\n## Checks\\n\\n- Checks, after every edit\")")
	}
	if !strings.Contains(base, "`blood check`, `blood lint`. No separate test command") {
		t.Fatal("assert failed: !strings.Contains(base, \"`blood check`, `blood lint`. No separate test command\")")
	}
	if !(!strings.Contains(base, "Frontend taste") && !strings.Contains(base, "Project memory DB")) {
		t.Fatal("assert failed: !(!strings.Contains(base, \"Frontend taste\") && !strings.Contains(base, \"Project memory DB\"))")
	}
	if err := h.Fs.WriteText("/repo/.deepmodebot/policy.xml", "<structure required=\"true\"/>"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/.deepmodebot/ci.yml", ""); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/.deepmodebot/sim.json", "{}"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/TASTE.md", ""); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/DESIGN.md", ""); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/UX_RULES.md", ""); err != nil {
		t.Fatal(err)
	}
	configured := RepoAudit{StaticChecks: []string{"check"}, TestChecks: []string{"test"}, RuntimeVerify: []string{"smoke"}}
	repo := agentsRepoBlock(h, configured, "/repo")
	if !(strings.Contains(repo, "Local CI gate") && strings.Contains(repo, "Folder structure and names")) {
		t.Fatal("assert failed: !(strings.Contains(repo, \"Local CI gate\") && strings.Contains(repo, \"Folder structure and names\"))")
	}
	if !(strings.Contains(repo, "Self-Improvement Memory") && strings.Contains(repo, "Live proof: the `smoke` skill.")) {
		t.Fatal("assert failed: !(strings.Contains(repo, \"Self-Improvement Memory\") && strings.Contains(repo, \"Live proof: the `smoke` skill.\"))")
	}
	if !(strings.Contains(repo, "obey `TASTE.md`") && !strings.Contains(repo, "Art-direction contract")) {
		t.Fatal("assert failed: !(strings.Contains(repo, \"obey `TASTE.md`\") && !strings.Contains(repo, \"Art-direction contract\"))")
	}
	omp := agentsOmpRulesBlock(h, configured, "/repo")
	if !(strings.HasPrefix(omp, agentsBegin+"\n- Execute inline") && strings.HasSuffix(omp, agentsEnd+"\n")) {
		t.Fatal("assert failed: !(strings.HasPrefix(omp, agentsBegin + \"\\n- Execute inline\") && strings.HasSuffix(omp, agentsEnd + \"\\n\"))")
	}
	if !(strings.Contains(omp, "Repo tests: `test`.") && strings.Contains(omp, "obey `TASTE.md`, `UX_RULES.md`")) {
		t.Fatal("assert failed: !(strings.Contains(omp, \"Repo tests: `test`.\") && strings.Contains(omp, \"obey `TASTE.md`, `UX_RULES.md`\"))")
	}
}

func Test_AgentsBlocks_InstructionsGuideProjectsWithoutChecksThroughInitialFrontendSetup(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo/src"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/src/page.tsx", ""); err != nil {
		t.Fatal(err)
	}
	repo := agentsRepoBlock(h, RepoAudit{}, "/repo")
	if !(strings.Contains(repo, "No fast static check") && strings.Contains(repo, "No test command")) {
		t.Fatal("assert failed: !(strings.Contains(repo, \"No fast static check\") && strings.Contains(repo, \"No test command\"))")
	}
	if !strings.Contains(repo, "Taste constitution (lock before new/rewritten UI)") {
		t.Fatal("assert failed: !strings.Contains(repo, \"Taste constitution (lock before new/rewritten UI)\")")
	}
	if !strings.Contains(agentsOmpRulesBlock(h, RepoAudit{}, "/repo"), "lock user-approved Web") {
		t.Fatal("assert failed: !strings.Contains(agentsOmpRulesBlock(h, RepoAudit{}, \"/repo\"), \"lock user-approved Web\")")
	}
	if err := h.Fs.WriteText("/repo/DESIGN.md", ""); err != nil {
		t.Fatal(err)
	}
	design := agentsRepoBlock(h, RepoAudit{}, "/repo")
	if !strings.Contains(design, "Art-direction contract: obey `DESIGN.md`") {
		t.Fatal("assert failed: !strings.Contains(design, \"Art-direction contract: obey `DESIGN.md`\")")
	}
	if !strings.Contains(agentsOmpRulesBlock(h, RepoAudit{}, "/repo"), "obey `DESIGN.md`") {
		t.Fatal("assert failed: !strings.Contains(agentsOmpRulesBlock(h, RepoAudit{}, \"/repo\"), \"obey `DESIGN.md`\")")
	}
}
