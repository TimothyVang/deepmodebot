package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_HookRules_HookEvalReadsStandaloneLiteralShellCallsAndKeepsQuotedBytes(t *testing.T) {
	code := "é sh( \n'git status'); sh`git diff`; sh(\"echo \\\"notes\\\"\")"
	if !rt.Equal(hookExtractEvalShellSnippets(code), []string{"git status", "git diff", `echo \"notes\"`}) {
		t.Fatal("assert failed: !rt.Equal(hookExtractEvalShellSnippets(code), []string{\"git status\", \"git diff\", `echo \\\"notes\\\"`})")
	}
	if !rt.Equal(hookExtractEvalShellSnippets("sh(`αβ`); sh('')"), []string{"αβ", ""}) {
		t.Fatal("assert failed: !rt.Equal(hookExtractEvalShellSnippets(\"sh(`αβ`); sh('')\"), []string{\"αβ\", \"\"})")
	}
}

func Test_HookRules_HookEvalIgnoresNamespacedComputedAndIncompleteShellCalls(t *testing.T) {
	code := "obj.sh('a'); finish('b'); _sh('c'); sh(variable); sh('unterminated"
	if len(hookExtractEvalShellSnippets(code)) != 0 {
		t.Fatal("assert failed: len(hookExtractEvalShellSnippets(code)) != 0")
	}
}
