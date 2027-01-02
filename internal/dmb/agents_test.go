package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_Agents_AgentChecksIdentifyMissingScriptsInManagedLinesAndIgnorePersonalExamples(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo/.omp"); err != nil {
		t.Fatal(err)
	}
	text := "Try `npm run personal`\r\n" + agentsBegin + "\r\n- Fast checks, after every edit: `npm run lint`, `npm run check`.\r\n- Tests, before calling a part done: `npm test`.\r\n" + agentsEnd + "\r\n"
	if err := h.Fs.WriteText("/repo/AGENTS.md", text); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/CLAUDE.md", "@AGENTS.md\n"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/.omp/RULES.md", agentsBegin+"\n- Repo tests: `npm run test:blood`.\n"+agentsEnd+"\n"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/package.json", `{"scripts":{"lint":"lint .","check":"   ","test":false}}`); err != nil {
		t.Fatal(err)
	}
	issues := agentsCheck(h, "/repo")
	if len(issues) != 3 {
		t.Fatal("assert failed: len(issues) != 3")
	}
	if !(strings.HasPrefix(issues[0], "AGENTS.md:3:") && strings.Contains(issues[0], "npm run check")) {
		t.Fatal("assert failed: !(strings.HasPrefix(issues[0], \"AGENTS.md:3:\") && strings.Contains(issues[0], \"npm run check\"))")
	}
	if !(strings.HasPrefix(issues[1], "AGENTS.md:4:") && strings.Contains(issues[1], "npm test")) {
		t.Fatal("assert failed: !(strings.HasPrefix(issues[1], \"AGENTS.md:4:\") && strings.Contains(issues[1], \"npm test\"))")
	}
	if !(strings.HasPrefix(issues[2], ".omp/RULES.md:2:") && strings.Contains(issues[2], "npm run test:blood")) {
		t.Fatal("assert failed: !(strings.HasPrefix(issues[2], \".omp/RULES.md:2:\") && strings.Contains(issues[2], \"npm run test:blood\"))")
	}
	v, err := h.Fs.ReadText("/repo/AGENTS.md")
	if err != nil {
		t.Fatal(err)
	}
	if v != text {
		t.Fatal("assert failed: v != text")
	}
	if err := h.Fs.WriteText("/repo/package.json", `{"scripts":{"lint":"lint .","check":"check","test":"test","test:blood":"blood test"}}`); err != nil {
		t.Fatal(err)
	}
	if len(agentsCheck(h, "/repo")) != 0 {
		t.Fatal("assert failed: len(agentsCheck(h, \"/repo\")) != 0")
	}
}

func Test_Agents_AgentInstructionGenerationSkipsBlankScriptsAndNpmPlaceholderTests(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/package.json", `{"scripts":{"lint":null,"check":"  ","test":"echo No test specified"}}`); err != nil {
		t.Fatal(err)
	}
	audit := agentsAuditRepo(h, "/repo")
	if !(len(audit.StaticChecks) == 0 && len(audit.TestChecks) == 0) {
		t.Fatal("assert failed: !(len(audit.StaticChecks) == 0 && len(audit.TestChecks) == 0)")
	}
}
