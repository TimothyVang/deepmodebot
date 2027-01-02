package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_Constraints_CODEOWNERSUsesFirstAvailableFileAndFinalMatchingRuleIncludingUnownedPaths(t *testing.T) {
	var files rt.Map[string, string]
	files.Insert("CODEOWNERS", "* @ignored")
	files.Insert(".github/CODEOWNERS", `* @all
/src/** @engine
src/private.rs
src/a?.rs @team @other # note
file[1].txt @literal`)
	rules := ownershipRules(files)
	if intelOwners(rules, "src/sub/lib.rs")[0] != "@engine" {
		t.Fatal("assert failed: intelOwners(rules, \"src/sub/lib.rs\")[0] != \"@engine\"")
	}
	if len(intelOwners(rules, "src/private.rs")) != 0 {
		t.Fatal("assert failed: len(intelOwners(rules, \"src/private.rs\")) != 0")
	}
	if len(intelOwners(rules, "src/ab.rs")) != 2 {
		t.Fatal("assert failed: len(intelOwners(rules, \"src/ab.rs\")) != 2")
	}
	if intelOwners(rules, "docs/file[1].txt")[0] != "@literal" {
		t.Fatal("assert failed: intelOwners(rules, \"docs/file[1].txt\")[0] != \"@literal\"")
	}
	if intelOwners(rules, "docs/file1.txt")[0] != "@all" {
		t.Fatal("assert failed: intelOwners(rules, \"docs/file1.txt\")[0] != \"@all\"")
	}
}

func Test_Constraints_ConstraintsDeduplicateReferencesPerLineScreenExcerptsAndCapInDocumentOrder(t *testing.T) {
	var files rt.Map[string, string]
	files.Insert("src/x.rs", "")
	files.Insert("docs/z.md", `src/x.rs
src/x.rs
src/x.rs
src/x.rs
src/x.rs
src/x.rs
src/x.rs
src/x.rs`)
	files.Insert("docs/a.md", "secret src/x.rs\nsrc/x.rs [x](../src/x.rs#one)\n[ref](../src/x.rs)")
	index := constraintIndex(files)
	entries, _ := index.GetClone("src/x.rs")
	if len(entries) != 8 {
		t.Fatal("assert failed: len(entries) != 8")
	}
	if !(entries[0].Path == "docs/a.md" && entries[0].Line == 2) {
		t.Fatal("assert failed: !(entries[0].Path == \"docs/a.md\" && entries[0].Line == 2)")
	}
	if !(entries[1].Line == 3 && entries[7].Line == 6) {
		t.Fatal("assert failed: !(entries[1].Line == 3 && entries[7].Line == 6)")
	}
}
