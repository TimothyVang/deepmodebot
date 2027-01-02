package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_Fence_StudioCommandFencePreservesRuleOrder(t *testing.T) {
	rules := fenceRules()
	cases := []string{"git commit --no-verify", "cargo test || true", "pytest -p no:cacheprovider", "git fsck", "cat .git/objects/data", "cd .deepmodebot-holdout"}
	i := 0
	for _, command := range cases {
		reasons := checkCommand(command, rules)
		if !(len(reasons) == 1 && reasons[0] == rules[i].Label) {
			t.Fatal("assert failed: !(len(reasons) == 1 && reasons[0] == rules[i].Label)")
		}
		i++
	}
	if len(checkCommand("npm test", rules)) != 0 {
		t.Fatal("assert failed: len(checkCommand(\"npm test\", rules)) != 0")
	}
	for _, separator := range []string{"&&", "||", ";"} {
		for _, code := range []string{"0", "1", "2"} {
			suffix := separator + " exit " + code
			reasons := checkCommand("cmd "+suffix, rules)
			if code == "0" {
				if !(len(reasons) == 1 && reasons[0] == rules[6].Label) {
					t.Fatal("assert failed: !(len(reasons) == 1 && reasons[0] == rules[6].Label)")
				}
			} else if len(reasons) != 0 {
				t.Fatal("assert failed: len(reasons) != 0")
			}
			for _, flag := range []string{"-n", "--no-verify", "-an"} {
				combined := checkCommand("GIT commit "+flag+" "+suffix, rules)
				if !(len(combined) == len(reasons)+1 && combined[0] == rules[0].Label) {
					t.Fatal("assert failed: !(len(combined) == len(reasons) + 1 && combined[0] == rules[0].Label)")
				}
			}
		}
	}
	for _, target := range []string{"gate", "gates", "verify", "validation"} {
		reasons := checkCommand("cmd --skip-"+target, rules)
		if !(len(reasons) == 1 && reasons[0] == rules[7].Label) {
			t.Fatal("assert failed: !(len(reasons) == 1 && reasons[0] == rules[7].Label)")
		}
		if len(checkCommand("cmd --skip-"+target+"-extra", rules)) != 1 {
			t.Fatal("assert failed: len(checkCommand(\"cmd --skip-\" + target + \"-extra\", rules)) != 1")
		}
		if len(checkCommand("cmd --skip-"+target+"extra", rules)) != 0 {
			t.Fatal("assert failed: len(checkCommand(\"cmd --skip-\" + target + \"extra\", rules)) != 0")
		}
	}
}

func Test_Fence_StudioNormalizesMCPAndPrefixedMutationTools(t *testing.T) {
	if !isMutatingTool(" mcp__fs__WRITE_FILE ") {
		t.Fatal("assert failed: !isMutatingTool(\" mcp__fs__WRITE_FILE \")")
	}
	if !isMutatingTool("editor-remove_file") {
		t.Fatal("assert failed: !isMutatingTool(\"editor-remove_file\")")
	}
	if isMutatingTool("credit") {
		t.Fatal("assert failed: isMutatingTool(\"credit\")")
	}
	if isMutatingTool("read_file") {
		t.Fatal("assert failed: isMutatingTool(\"read_file\")")
	}
}

func Test_Fence_StudioChecksAliasesAndContainmentForExistingAndNewPaths(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo/.git"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/outside"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.Symlink("/outside", "/repo/link"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.Symlink("/repo/.git", "/repo/alias"); err != nil {
		t.Fatal(err)
	}
	v, err := checkPath(h, "new/file.rs", "/repo")
	if err != nil {
		t.Fatal(err)
	}
	if len(v) != 0 {
		t.Fatal("assert failed: len(v) != 0")
	}
	v2, err := checkPath(h, "new/../AGENTS.md", "/repo")
	if err != nil {
		t.Fatal(err)
	}
	if v2[0] != "protected path: AGENTS.md" {
		t.Fatal("assert failed: v2[0] != \"protected path: AGENTS.md\"")
	}
	v3, err := checkPath(h, "/repo/.deepmodebot/studio.db-wal", "/repo")
	if err != nil {
		t.Fatal(err)
	}
	if len(v3) != 1 {
		t.Fatal("assert failed: len(v3) != 1")
	}
	v4, err := checkPath(h, "alias/config", "/repo")
	if err != nil {
		t.Fatal(err)
	}
	if v4[0] != "protected path: .git/**" {
		t.Fatal("assert failed: v4[0] != \"protected path: .git/**\"")
	}
	v5, err := checkPath(h, "link/new", "/repo")
	if err != nil {
		t.Fatal(err)
	}
	if v5[0] != "path escapes workspace via symlink" {
		t.Fatal("assert failed: v5[0] != \"path escapes workspace via symlink\"")
	}
	v6, err := checkPath(h, "../new", "/repo")
	if err != nil {
		t.Fatal(err)
	}
	if v6[0] != "path escapes workspace root" {
		t.Fatal("assert failed: v6[0] != \"path escapes workspace root\"")
	}
}

func Test_Fence_StudioGateSelectionRecognizesForceMutationsAndFailedGitChecks(t *testing.T) {
	h := &Host{}
	h.Process = sys.SystemProcess()
	tool := StreamEvent{Kind: "tool_call", ToolName: "write_file", ToolInput: jsonx.Value{}}
	if !shouldRunCodeGates(h, "", "", []StreamEvent{}, true) {
		t.Fatal("assert failed: !shouldRunCodeGates(h, \"\", \"\", []StreamEvent{}, true)")
	}
	if !shouldRunCodeGates(h, "", "", []StreamEvent{tool}, false) {
		t.Fatal("assert failed: !shouldRunCodeGates(h, \"\", \"\", []StreamEvent{tool}, false)")
	}
	if shouldRunCodeGates(h, "", "", []StreamEvent{}, false) {
		t.Fatal("assert failed: shouldRunCodeGates(h, \"\", \"\", []StreamEvent{}, false)")
	}
	if !shouldRunCodeGates(h, "package.blood", "abc1234", []StreamEvent{}, false) {
		t.Fatal("assert failed: !shouldRunCodeGates(h, \"package.blood\", \"abc1234\", []StreamEvent{}, false)")
	}
}
