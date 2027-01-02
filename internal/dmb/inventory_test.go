package dmb

import (
	"slices"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_Inventory_InventoryKeepsExplicitTargetsAndDesignDecisionsFirst(t *testing.T) {
	files := inventoryPaths("a.md\x00src/foo.rs\x00docs/adr/x.md\x00CODEOWNERS\x00b.md\x00src/bar.rs\x00", "edit b.md")
	if len(files) != 6 {
		t.Fatal("assert failed: len(files) != 6")
	}
	if !(files[0] == "CODEOWNERS" && files[1] == "b.md" && files[2] == "docs/adr/x.md") {
		t.Fatal("assert failed: !(files[0] == \"CODEOWNERS\" && files[1] == \"b.md\" && files[2] == \"docs/adr/x.md\")")
	}
	if !(files[3] == "src/foo.rs" && files[4] == "src/bar.rs" && files[5] == "a.md") {
		t.Fatal("assert failed: !(files[3] == \"src/foo.rs\" && files[4] == \"src/bar.rs\" && files[5] == \"a.md\")")
	}
	for _, name := range []string{"src/.env.local.py", "Secrets/foo.rs", "a/CREDENTIALS.js", "id_ed25519.md", "node_modules/a.ts", "a.min.js", "x.pem", ".scratch/a.py"} {
		if intelReadable(name) {
			t.Fatal("assert failed: intelReadable(name)")
		}
	}
}

func Test_Inventory_GitEvidencePreservesBothRenamePathsAndCountsRepeatedChanges(t *testing.T) {
	git := parseGitEvidence(new("R  new path.rs\x00old.rs\x00?? file.md\x00"), new("a.rs\n\nb.rs\r\na.rs\n"))
	if !(git.Complete && len(git.Dirty) == 3) {
		t.Fatal("assert failed: !(git.Complete && len(git.Dirty) == 3)")
	}
	if !(slices.Contains(git.Dirty, "old.rs") && slices.Contains(git.Dirty, "new path.rs")) {
		t.Fatal("assert failed: !(slices.Contains(git.Dirty, \"old.rs\") && slices.Contains(git.Dirty, \"new path.rs\"))")
	}
	v, ok := git.Churn.Get("a.rs")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if v != 2 {
		t.Fatal("assert failed: v != 2")
	}
	v2, ok2 := git.Churn.Get("b.rs")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if v2 != 1 {
		t.Fatal("assert failed: v2 != 1")
	}
	if parseGitEvidence(new(""), nil).Complete {
		t.Fatal("assert failed: parseGitEvidence(new(\"\"), nil).Complete")
	}
}

func Test_Inventory_InventoryExcludesLinksOutOfAWorkspaceAndOversizedFiles(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/repo-other"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/ok.rs", "ok"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo-other/out.rs", "external"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.Symlink("/repo-other", "/repo/sub"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.Symlink("/repo/ok.rs", "/repo/link.rs"); err != nil {
		t.Fatal(err)
	}
	large := "x"
	for range 19 {
		large = large + large
	}
	if err := h.Fs.WriteText("/repo/large.rs", large); err != nil {
		t.Fatal(err)
	}
	scan, err := collectInventory(h, "/repo", []string{"sub/out.rs", "link.rs", "ok.rs", "large.rs"})
	if err != nil {
		t.Fatal(err)
	}
	if scan.Files.Len() != 1 {
		t.Fatal("assert failed: scan.Files.Len() != 1")
	}
	v, ok := scan.Files.Get("ok.rs")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if v != "ok" {
		t.Fatal("assert failed: v != \"ok\"")
	}
	if scan.Truncated {
		t.Fatal("assert failed: scan.Truncated")
	}
}
