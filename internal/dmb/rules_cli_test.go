package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_RulesCLI_OwnerDecisionSelectionExcludesRootAndFlags(t *testing.T) {
	if !rt.Equal(rulesIds([]string{"--root", "folder", "abc", "--all", "--root=other", "def"}), []string{"abc", "def"}) {
		t.Fatal("assert failed: !rt.Equal(rulesIds([]string{\"--root\", \"folder\", \"abc\", \"--all\", \"--root=other\", \"def\"}), []string{\"abc\", \"def\"})")
	}
}
