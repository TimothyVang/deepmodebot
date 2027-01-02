package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_RulesGuardPaths_OwnerRuleGlobClassesMalformedClassesAndSeparators(t *testing.T) {
	if !rulesGlobMatch("*/[A-Z]G?NTS.md", "repo/sub/AGENTS.md") {
		t.Fatal("assert failed: !rulesGlobMatch(\"*/[A-Z]G?NTS.md\", \"repo/sub/AGENTS.md\")")
	}
	if rulesGlobMatch("*/[!A-Z]*", "repo/AGENTS.md") {
		t.Fatal("assert failed: rulesGlobMatch(\"*/[!A-Z]*\", \"repo/AGENTS.md\")")
	}
	if !rulesGlobMatch("*/[!a-z]*", "repo/AGENTS.md") {
		t.Fatal("assert failed: !rulesGlobMatch(\"*/[!a-z]*\", \"repo/AGENTS.md\")")
	}
	if !rulesGlobMatch("file[1.txt", "file[1.txt") {
		t.Fatal("assert failed: !rulesGlobMatch(\"file[1.txt\", \"file[1.txt\")")
	}
	if !rulesGlobMatch("src/?.ts", "src/é.ts") {
		t.Fatal("assert failed: !rulesGlobMatch(\"src/?.ts\", \"src/é.ts\")")
	}
}

func Test_RulesGuardPaths_OwnerRuleWriterDetectionExcludesStdoutAndReadOnlyCode(t *testing.T) {
	if !rulesWritesCode("open('AGENTS.md', 'r+b')") {
		t.Fatal("assert failed: !rulesWritesCode(\"open('AGENTS.md', 'r+b')\")")
	}
	if !rulesWritesCode("fs.writeFileSync('AGENTS.md', text)") {
		t.Fatal("assert failed: !rulesWritesCode(\"fs.writeFileSync('AGENTS.md', text)\")")
	}
	if !rulesWritesCode("Set-Content AGENTS.md example") {
		t.Fatal("assert failed: !rulesWritesCode(\"Set-Content AGENTS.md example\")")
	}
	if rulesWritesCode("stdout.write('AGENTS.md'); stderr.write('AGENTS.md')") {
		t.Fatal("assert failed: rulesWritesCode(\"stdout.write('AGENTS.md'); stderr.write('AGENTS.md')\")")
	}
	if rulesWritesCode("open('AGENTS.md', 'rb')") {
		t.Fatal("assert failed: rulesWritesCode(\"open('AGENTS.md', 'rb')\")")
	}
}

func Test_RulesGuardPaths_OwnerRuleGuardDistinguishesHomeProjectAndLinkDeletion(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	h.Process = sys.SystemProcess()
	h.Env.Set("HOME", "/home")
	if err := h.Fs.MakeDirAll("/home/.deepmodebot/rules"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/repo/.deepmodebot/rules"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/repo/.git"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/repo/src"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/home/.deepmodebot/rules/ledger.json", "{}"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/.deepmodebot/rules/ledger.json", "{}"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/AGENTS.md", "Keep changes focused"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.Symlink("AGENTS.md", "/repo/alias.md"); err != nil {
		t.Fatal(err)
	}
	root, err := realPath(h, "/repo")
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(rulesGuardCheck(h, root, []string{"src/../AGENTS.md"}, ""), new(rulesScopeReason(h, root, "AGENTS.md"))) {
		t.Fatal("assert failed: !rt.Equal(rulesGuardCheck(h, root, []string{\"src/../AGENTS.md\"}, \"\"), new(rulesScopeReason(h, root, \"AGENTS.md\")))")
	}
	if rulesGuardCheck(h, root, []string{"src/main.rs"}, "") != nil {
		t.Fatal("assert failed: rulesGuardCheck(h, root, []string{\"src/main.rs\"}, \"\") != nil")
	}
	if !rt.Equal(rulesGuardCheck(h, root, []string{"~/.codex/config.toml"}, ""), new(rulesScopeReason(h, "/home", ".codex/config.toml"))) {
		t.Fatal("assert failed: !rt.Equal(rulesGuardCheck(h, root, []string{\"~/.codex/config.toml\"}, \"\"), new(rulesScopeReason(h, \"/home\", \".codex/config.toml\")))")
	}
	if rulesTokenReason(h, root, "alias.md", false, false) == nil {
		t.Fatal("assert failed: rulesTokenReason(h, root, \"alias.md\", false, false) == nil")
	}
	if rulesTokenReason(h, root, "alias.md", true, false) != nil {
		t.Fatal("assert failed: rulesTokenReason(h, root, \"alias.md\", true, false) != nil")
	}
	if !rt.Equal(rulesTokenReason(h, root, ".deepmodebot", true, false), new(ruleStoreReason)) {
		t.Fatal("assert failed: !rt.Equal(rulesTokenReason(h, root, \".deepmodebot\", true, false), new(ruleStoreReason))")
	}
	if rulesTokenReason(h, root, "*.md", false, true) == nil {
		t.Fatal("assert failed: rulesTokenReason(h, root, \"*.md\", false, true) == nil")
	}
	if rulesTokenReason(h, root, "src/*.missing", false, true) == nil {
		t.Fatal("assert failed: rulesTokenReason(h, root, \"src/*.missing\", false, true) == nil")
	}
	if rulesTokenReason(h, root, "src/*.missing", false, false) != nil {
		t.Fatal("assert failed: rulesTokenReason(h, root, \"src/*.missing\", false, false) != nil")
	}
	if rulesCodeReason(h, root, "fs.writeFileSync('AGENTS.md', value)") == nil {
		t.Fatal("assert failed: rulesCodeReason(h, root, \"fs.writeFileSync('AGENTS.md', value)\") == nil")
	}
}
