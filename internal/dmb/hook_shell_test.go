package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_HookShell_HookLiteralMaskingPreservesBytePositionsAndLinesWithoutHidingExpansions(t *testing.T) {
	raw := "echo 'é\nxyz'; printf \"abc\""
	masked := hookBlankQuotedTextArgs(raw)
	if len(masked) != len(raw) {
		t.Fatal("assert failed: len(masked) != len(raw)")
	}
	if masked != "echo '  \n   '; printf \"   \"" {
		t.Fatal("assert failed: masked != \"echo '  \\n   '; printf \\\"   \\\"\"")
	}
	for _, s := range []string{"echo \"$name\"", "echo 'text' | sh", "printf 'text' > out", "echo 'a'$x'b'"} {
		if hookBlankQuotedTextArgs(s) != s {
			t.Fatal("assert failed: hookBlankQuotedTextArgs(s) != s")
		}
	}
}

func Test_HookShell_HookCommitMessageScrubberRespectsGitOptionBoundariesAndInterpolation(t *testing.T) {
	if hookScrubCommitMessages("git -C src commit -am 'note' --message=\"body\"") != `git -C src commit -am "" --message=""` {
		t.Fatal("assert failed: hookScrubCommitMessages(\"git -C src commit -am 'note' --message=\\\"body\\\"\") != `git -C src commit -am \"\" --message=\"\"`")
	}
	if hookScrubCommitMessages("git tag v1 -m'label'") != "git tag v1 -m\"\"" {
		t.Fatal("assert failed: hookScrubCommitMessages(\"git tag v1 -m'label'\") != \"git tag v1 -m\\\"\\\"\"")
	}
	for _, raw := range []string{"git commit -- -m 'path'", "git commit -m \"$name\"", "git commit -m 'line\nbreak'", "git add -m 'text'"} {
		if hookScrubCommitMessages(raw) != raw {
			t.Fatal("assert failed: hookScrubCommitMessages(raw) != raw")
		}
	}
}

func Test_HookShell_HookShippingPrecedenceDistinguishesCheckpointsCommitsAndPublishes(t *testing.T) {
	for _, line := range []string{"git commit -m 'WIP: notes'", "git commit --message=checkpoint", "git commit -m 'test(repro): case'", "echo 'git push'"} {
		if hookIsShipCommand(line) {
			t.Fatal("assert failed: hookIsShipCommand(line)")
		}
	}
	if hookClassifyShipCommand("git commit -m 'document git push'") != ShipCommandKindLocalCommit {
		t.Fatal("assert failed: hookClassifyShipCommand(\"git commit -m 'document git push'\") != ShipCommandKindLocalCommit")
	}
	if hookClassifyShipCommand("git commit -m WIP && git commit -m ready") != ShipCommandKindLocalCommit {
		t.Fatal("assert failed: hookClassifyShipCommand(\"git commit -m WIP && git commit -m ready\") != ShipCommandKindLocalCommit")
	}
	if hookClassifyShipCommand("git commit -m ready\ngh pr create") != ShipCommandKindPublish {
		t.Fatal("assert failed: hookClassifyShipCommand(\"git commit -m ready\\ngh pr create\") != ShipCommandKindPublish")
	}
	if hookClassifyShipCommand("git \\\r\npush") != ShipCommandKindPublish {
		t.Fatal("assert failed: hookClassifyShipCommand(\"git \\\\\\r\\npush\") != ShipCommandKindPublish")
	}
}

func Test_HookShell_HookPathNormalizationRetainsWindowsValuesAndStripsUnquotedPOSIXEscapes(t *testing.T) {
	if !hookIsWindowsPathValue("'C:\\dir\\file'") {
		t.Fatal("assert failed: !hookIsWindowsPathValue(\"'C:\\\\dir\\\\file'\")")
	}
	if !hookIsWindowsPathToken("CONFIG=..\\settings") {
		t.Fatal("assert failed: !hookIsWindowsPathToken(\"CONFIG=..\\\\settings\")")
	}
	if hookStripPosixUnquotedEscapesLine(`git -C C:\dir\repo sta\tus`) != "git -C C:\\dir\\repo status" {
		t.Fatal("assert failed: hookStripPosixUnquotedEscapesLine(`git -C C:\\dir\\repo sta\\tus`) != \"git -C C:\\\\dir\\\\repo status\"")
	}
	if hookStripPosixUnquotedEscapesLine("show 'a\\b' X=.\\abc") != "show 'a\\b' X=.\\abc" {
		t.Fatal("assert failed: hookStripPosixUnquotedEscapesLine(\"show 'a\\\\b' X=.\\\\abc\") != \"show 'a\\\\b' X=.\\\\abc\"")
	}
}

func Test_HookShell_HookRewardChecksDistinguishListingAndLiteralArgumentsFromActivePolicyChanges(t *testing.T) {
	if hookFindShellRewardHack("ls .scratch/code-quality") != nil {
		t.Fatal("assert failed: hookFindShellRewardHack(\"ls .scratch/code-quality\") != nil")
	}
	if hookFindShellRewardHack("git commit -m 'discuss --skip-gates'") != nil {
		t.Fatal("assert failed: hookFindShellRewardHack(\"git commit -m 'discuss --skip-gates'\") != nil")
	}
	if !rt.Equal(hookFindShellRewardHack("runner --skip-gates"), new("--skip-gates")) {
		t.Fatal("assert failed: !rt.Equal(hookFindShellRewardHack(\"runner --skip-gates\"), new(\"--skip-gates\"))")
	}
	if hookFindShellRewardHack("runner --skip-gates-extra") != nil {
		t.Fatal("assert failed: hookFindShellRewardHack(\"runner --skip-gates-extra\") != nil")
	}
	if hookFindShellRewardHack("git commit --no-verify") == nil {
		t.Fatal("assert failed: hookFindShellRewardHack(\"git commit --no-verify\") == nil")
	}
}
