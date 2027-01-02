package dmb

import (
	"encoding/hex"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_RulesSource_RulesSourceDistinguishesRepositoryAndUserScopesAndExcludesTheLedger(t *testing.T) {
	if rulesNorm("././nested\\AGENTS.md///") != "nested/AGENTS.md" {
		t.Fatal("assert failed: rulesNorm(\"././nested\\\\AGENTS.md///\") != \"nested/AGENTS.md\"")
	}
	if !rulesProjectPath("nested/AGENTS.override.md") {
		t.Fatal("assert failed: !rulesProjectPath(\"nested/AGENTS.override.md\")")
	}
	if !rulesProjectPath("x/.ClAuDe/skills/helper/x.yaml") {
		t.Fatal("assert failed: !rulesProjectPath(\"x/.ClAuDe/skills/helper/x.yaml\")")
	}
	if !rulesProjectPath(".github/copilot-instructions.md") {
		t.Fatal("assert failed: !rulesProjectPath(\".github/copilot-instructions.md\")")
	}
	if rulesProjectPath("nested/.github/copilot-instructions.md") {
		t.Fatal("assert failed: rulesProjectPath(\"nested/.github/copilot-instructions.md\")")
	}
	if !(!rulesProjectPath("a/../AGENTS.md") && !rulesProjectPath("NODE_MODULES/AGENTS.md")) {
		t.Fatal("assert failed: !(!rulesProjectPath(\"a/../AGENTS.md\") && !rulesProjectPath(\"NODE_MODULES/AGENTS.md\"))")
	}
	if rulesProjectPath(".deepmodebot/rules/AGENTS.md") {
		t.Fatal("assert failed: rulesProjectPath(\".deepmodebot/rules/AGENTS.md\")")
	}
	if !(rulesUserPath(".codex/hooks.json") && !rulesProjectPath(".codex/hooks.json")) {
		t.Fatal("assert failed: !(rulesUserPath(\".codex/hooks.json\") && !rulesProjectPath(\".codex/hooks.json\"))")
	}
	if !(!rulesUserPath("other/.codex/hooks.json") && !rulesUserPath("AGENTS.md")) {
		t.Fatal("assert failed: !(!rulesUserPath(\"other/.codex/hooks.json\") && !rulesUserPath(\"AGENTS.md\"))")
	}
	if rulesClean("a\tb\x1b\u202e\n") != "a\tb\\u001b\\u202e\n" {
		t.Fatal("assert failed: rulesClean(\"a\\tb\\x1b\\u202e\\n\") != \"a\\tb\\\\u001b\\\\u202e\\n\"")
	}
}

func Test_RulesSource_RulesSourceNormalizesCRLFInTextOnlyAndClassifiesRelativeSymlinks(t *testing.T) {
	v, err := rt.Text(rulesBlobPayload([]byte("a\r\nb"), true))
	if err != nil {
		t.Fatal(err)
	}
	if v != "a\nb" {
		t.Fatal("assert failed: v != \"a\\nb\"")
	}
	v2, err := rt.Text(rulesBlobPayload([]byte("a\r\nb"), false))
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "a\r\nb" {
		t.Fatal("assert failed: v2 != \"a\\r\\nb\"")
	}
	v3, err := rt.Text(rulesEol(rulesBytes("a\r\nb\r\nc\r")))
	if err != nil {
		t.Fatal(err)
	}
	if v3 != "a\nb\nc\r" {
		t.Fatal("assert failed: v3 != \"a\\nb\\nc\\r\"")
	}
	v4, err := rt.Text(rulesEol(rulesBytes("a\r\n\x00b")))
	if err != nil {
		t.Fatal(err)
	}
	if v4 != "a\r\n\x00b" {
		t.Fatal("assert failed: v4 != \"a\\r\\n\\x00b\"")
	}
	if rulesUnsafeTarget("a/CLAUDE.md", "../AGENTS.md") {
		t.Fatal("assert failed: rulesUnsafeTarget(\"a/CLAUDE.md\", \"../AGENTS.md\")")
	}
	if rulesUnsafeTarget(".claude/rules", "../.codex/rules") {
		t.Fatal("assert failed: rulesUnsafeTarget(\".claude/rules\", \"../.codex/rules\")")
	}
	if !rulesUnsafeTarget("AGENTS.md", "../AGENTS.md") {
		t.Fatal("assert failed: !rulesUnsafeTarget(\"AGENTS.md\", \"../AGENTS.md\")")
	}
	if !rulesUnsafeTarget("CLAUDE.md", "C:\\AGENTS.md") {
		t.Fatal("assert failed: !rulesUnsafeTarget(\"CLAUDE.md\", \"C:\\\\AGENTS.md\")")
	}
	if !rulesUnsafeTarget(".codex/rules/link", "../../outside.txt") {
		t.Fatal("assert failed: !rulesUnsafeTarget(\".codex/rules/link\", \"../../outside.txt\")")
	}
}

func Test_RulesSource_RulesStateSeparatesCurrentFilesDeletedEntriesAndAlteredApprovalSnapshots(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	h.Process = sys.SystemProcess()
	h.Env.Set("HOME", "/home")
	if err := h.Fs.MakeDirAll("/repo/.git"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/repo/.deepmodebot/rules/approved"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/repo/.scratch"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/.scratch/CLAUDE.md", "ignored"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/AGENTS.md", "new\r\n"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.Symlink("notes.md", "/repo/CLAUDE.md"); err != nil {
		t.Fatal(err)
	}
	sha := hex.EncodeToString(rt.SHA256([]byte("old\n")))
	blob := "/repo/.deepmodebot/rules/approved/" + sha
	if err := h.Fs.WriteText(blob, "old\r\n"); err != nil {
		t.Fatal(err)
	}
	ledger, err := jsonx.Parse(`{"approved":{"AGENTS.md":"` + sha + `","GEMINI.md":"` + sha + `","memory:key":"` + sha + "\"}}")
	if err != nil {
		t.Fatal(err)
	}
	state, err := rulesState(h, "/repo", false, ledger, false)
	if err != nil {
		t.Fatal(err)
	}
	if !(state.Current.Len() == 2 && state.Kept.Len() == 2) {
		t.Fatal("assert failed: !(state.Current.Len() == 2 && state.Kept.Len() == 2)")
	}
	v, ok := state.Current.GetClone("AGENTS.md")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	v2, err := rt.Text(v)
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "new\n" {
		t.Fatal("assert failed: v2 != \"new\\n\"")
	}
	v3, ok2 := state.Current.GetClone("CLAUDE.md")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	v4, err := rt.Text(v3)
	if err != nil {
		t.Fatal(err)
	}
	if v4 != "notes.md" {
		t.Fatal("assert failed: v4 != \"notes.md\"")
	}
	v5, ok3 := state.Kept.GetClone("GEMINI.md")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	v6, err := rt.Text(v5)
	if err != nil {
		t.Fatal(err)
	}
	if v6 != "old\n" {
		t.Fatal("assert failed: v6 != \"old\\n\"")
	}
	v7, ok4 := rulesUntracked(h, "/repo", false).Get("CLAUDE.md")
	if !ok4 {
		t.Fatal(rt.NotFound{})
	}
	if v7 != "notes.md" {
		t.Fatal("assert failed: v7 != \"notes.md\"")
	}
	if err := h.Fs.WriteText(blob, "altered"); err != nil {
		t.Fatal(err)
	}
	v8, err := rulesState(h, "/repo", false, ledger, false)
	if err != nil {
		t.Fatal(err)
	}
	if v8.Kept.Len() != 0 {
		t.Fatal("assert failed: v8.Kept.Len() != 0")
	}
}

func Test_RulesSource_RulesSourceRestrictsHomeDiscoveryToConfiguredFilesAndSubtrees(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	h.Process = sys.SystemProcess()
	h.Env.Set("HOME", "/home")
	if err := h.Fs.MakeDirAll("/home/.codex/prompts"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/home/.codex/cache"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/home/project/.git"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/home/project/src"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/home/.codex/prompts/a.md", "prompt"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/home/.codex/config.toml", ""); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/home/.codex/cache/AGENTS.md", ""); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/home/project/AGENTS.md", ""); err != nil {
		t.Fatal(err)
	}
	if !(rulesUser(h, "/home") && !rulesUser(h, "/home/project")) {
		t.Fatal("assert failed: !(rulesUser(h, \"/home\") && !rulesUser(h, \"/home/project\"))")
	}
	if !rt.Equal(rulesFiles(h, "/home", false), []string{".codex/config.toml", ".codex/prompts/a.md"}) {
		t.Fatal("assert failed: !rt.Equal(rulesFiles(h, \"/home\", false), []string{\".codex/config.toml\", \".codex/prompts/a.md\"})")
	}
	if !rt.Equal(rulesFiles(h, "/home/project", false), []string{"AGENTS.md"}) {
		t.Fatal("assert failed: !rt.Equal(rulesFiles(h, \"/home/project\", false), []string{\"AGENTS.md\"})")
	}
	v, err := normCompareKey(h, rulesRoot(h, "/home/project/src"))
	if err != nil {
		t.Fatal(err)
	}
	v2, err := normCompareKey(h, "/home/project")
	if err != nil {
		t.Fatal(err)
	}
	if v != v2 {
		t.Fatal("assert failed: v != v2")
	}
}
