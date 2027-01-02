package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_HookGitTokens_GitTokenNormalizationPreservesWindowsDirectoriesAssignmentsAndQuotedBoundaries(t *testing.T) {
	if hookNormalizeGitGuardLine(`cd -P dir\sub && "git" -C work\src status`) != "cd -P dir\\sub && git -C work\\src status" {
		t.Fatal("assert failed: hookNormalizeGitGuardLine(`cd -P dir\\sub && \"git\" -C work\\src status`) != \"cd -P dir\\\\sub && git -C work\\\\src status\"")
	}
	if hookNormalizeGitGuardLine(`GIT_DIR="C:\repo\.git" 'git' status`) != "GIT_DIR=C:\\repo\\.git git status" {
		t.Fatal("assert failed: hookNormalizeGitGuardLine(`GIT_DIR=\"C:\\repo\\.git\" 'git' status`) != \"GIT_DIR=C:\\\\repo\\\\.git git status\"")
	}
	if hookNormalizeGitGuardLine("env X='a b' /usr/bin/git 'log' 'a;b'") != "env X='a b' git log 'a;b'" {
		t.Fatal("assert failed: hookNormalizeGitGuardLine(\"env X='a b' /usr/bin/git 'log' 'a;b'\") != \"env X='a b' git log 'a;b'\"")
	}
	if hookNormalizeGitGuardLine("g`it st`atus; g\\it l'og' café") != "git status; git log café" {
		t.Fatal("assert failed: hookNormalizeGitGuardLine(\"g`it st`atus; g\\\\it l'og' café\") != \"git status; git log café\"")
	}
}

func Test_HookGitTokens_GitCommandLinesJoinContinuationsAndFilterPlainSearchLinesBeforeMetricChecks(t *testing.T) {
	lines, git, err := hookGuardLines("rg git\ngit\\\r\nstatus\ngit`\nlog\t--oneline\n")
	if err != nil {
		t.Fatal(err)
	}
	if !(rt.Equal(lines, []string{"git status", "git log --oneline"}) && rt.Equal(git, lines)) {
		t.Fatal("assert failed: !(rt.Equal(lines, []string{\"git status\", \"git log --oneline\"}) && rt.Equal(git, lines))")
	}
	if rt.Try2(hookGuardLines("score --min 0.01")).Err == nil {
		t.Fatal("assert failed: rt.Try2(hookGuardLines(\"score --min 0.01\")).Err == nil")
	}
}

func Test_HookGitTokens_GitRulesSeeBlankedTextArgumentsWhileTheLedgerRetainsLiteralContent(t *testing.T) {
	lines, git, err := hookGuardLines("echo 'git log'; git status")
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(lines, []string{"echo 'git log'; git status"}) {
		t.Fatal("assert failed: !rt.Equal(lines, []string{\"echo 'git log'; git status\"})")
	}
	if !rt.Equal(git, []string{"echo '       '; git status"}) {
		t.Fatal("assert failed: !rt.Equal(git, []string{\"echo '       '; git status\"})")
	}
}
