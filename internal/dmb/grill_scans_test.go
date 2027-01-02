package dmb

import (
	"encoding/hex"
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_GrillScans_SelfGrillChecksReceiptFormatFailedCountsAndPathPrecedenceOverFilenameHashes(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo/.scratch/ui-gate"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/repo/src"); err != nil {
		t.Fatal(err)
	}
	path := "/repo/.scratch/ui-gate/ui-gate-receipt.json"
	files := []string{"src/theme.css"}
	if grillUIReceiptStatus(h, "/repo", []string{}) != "none" {
		t.Fatal("assert failed: grillUIReceiptStatus(h, \"/repo\", []string{}) != \"none\"")
	}
	if !strings.HasPrefix(grillUIReceiptStatus(h, "/repo", files), "missing") {
		t.Fatal("assert failed: !strings.HasPrefix(grillUIReceiptStatus(h, \"/repo\", files), \"missing\")")
	}
	if err := h.Fs.WriteText(path, "{"); err != nil {
		t.Fatal(err)
	}
	if grillUIReceiptStatus(h, "/repo", files) != "invalid (unreadable JSON)" {
		t.Fatal("assert failed: grillUIReceiptStatus(h, \"/repo\", files) != \"invalid (unreadable JSON)\"")
	}
	if err := h.Fs.WriteText(path, `{"ok":false,"counts":{"P1":2}}`); err != nil {
		t.Fatal(err)
	}
	if grillUIReceiptStatus(h, "/repo", files) != "failed ({\"P1\":2})" {
		t.Fatal("assert failed: grillUIReceiptStatus(h, \"/repo\", files) != \"failed ({\\\"P1\\\":2})\"")
	}
	if err := h.Fs.WriteText("/repo/src/theme.css", "body"); err != nil {
		t.Fatal(err)
	}
	hash := hex.EncodeToString(rt.SHA256([]byte("body")))
	if err := h.Fs.WriteText(path, `{"ok":true,"file_hashes":{"theme.css":"`+hash+"\"}}"); err != nil {
		t.Fatal(err)
	}
	if grillUIReceiptStatus(h, "/repo", files) != "fresh (ok=true)" {
		t.Fatal("assert failed: grillUIReceiptStatus(h, \"/repo\", files) != \"fresh (ok=true)\"")
	}
	if err := h.Fs.WriteText(path, `{"ok":true,"file_hashes":{"theme.css":"`+hash+`","src/theme.css":"different"}}`); err != nil {
		t.Fatal(err)
	}
	if grillUIReceiptStatus(h, "/repo", files) != "stale (modified since capture: src/theme.css)" {
		t.Fatal("assert failed: grillUIReceiptStatus(h, \"/repo\", files) != \"stale (modified since capture: src/theme.css)\"")
	}
}

func Test_GrillScans_SelfGrillScansBloodBackendCodeAndSkipsSeparateTestModules(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	paths := []string{"db_test.blood", "db.blood", "db_tests.blood"}
	for _, path := range paths {
		if err := h.Fs.WriteText("/repo/"+path, "let statement = \"PRAGMA synchronous=FULL\""); err != nil {
			t.Fatal(err)
		}
	}
	findings := grillBackendPerfTraps(h, "/repo", paths)
	if !(len(findings) == 1 && boardDisplay(findings[0], "file", "") == "db.blood") {
		t.Fatal("assert failed: !(len(findings) == 1 && boardDisplay(findings[0], \"file\", \"\") == \"db.blood\")")
	}
}

func Test_GrillScans_SelfGrillScansProductionProofAndBackendFilesAndKeepsUIRuleNames(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo/tests"); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"/repo", "/repo/tests"} {
		if err := h.Fs.WriteText(dir+"/main.lean", "theorem example1 : True := by sorry"); err != nil {
			t.Fatal(err)
		}
		if err := h.Fs.WriteText(dir+"/main.sql", "PRAGMA synchronous=FULL"); err != nil {
			t.Fatal(err)
		}
	}
	proofs := grillProofEscapes(h, "/repo", []string{"tests/main.lean", "main.lean"})
	if !(len(proofs) == 1 && boardDisplay(proofs[0], "rule_id", "") == "PROOF-LEAN-SORRY") {
		t.Fatal("assert failed: !(len(proofs) == 1 && boardDisplay(proofs[0], \"rule_id\", \"\") == \"PROOF-LEAN-SORRY\")")
	}
	perf := grillBackendPerfTraps(h, "/repo", []string{"main.sql", "tests/main.sql"})
	if !(len(perf) == 1 && boardDisplay(perf[0], "rule_id", "") == "PERF-SQLITE-002") {
		t.Fatal("assert failed: !(len(perf) == 1 && boardDisplay(perf[0], \"rule_id\", \"\") == \"PERF-SQLITE-002\")")
	}
	if err := h.Fs.WriteText("/repo/Page.tsx", "<section className=\"cursor-none\">Show cursor</section>"); err != nil {
		t.Fatal(err)
	}
	hits := grillUIFindings(h, "/repo", []string{"Page.tsx"})
	var found bool
	found2 := false
	for _, hit := range hits {
		if boardDisplay(hit, "rule", "") == "ui-cursor-none" {
			found = true
			found2 = true
			break
		}
	}
	if !found2 {
		found = false
	}
	if !found {
		t.Fatal("assert failed: !found")
	}
}

func Test_GrillScans_SelfGrillRewardFallbackScansFullTextOnlyWhenNoLinesAreAdded(t *testing.T) {
	text := "def test_demo():\n    assert True"
	rows := grillRewardRows("tests/test_demo.py", text, []SlopLine{}, []RewardHunk{})
	if !(!(len(rows) == 0) && rows[0].Lookup("fix") != nil && rows[0].Lookup("guardrail_id") == nil) {
		t.Fatal("assert failed: !(!(len(rows) == 0) && rows[0].Lookup(\"fix\") != nil && rows[0].Lookup(\"guardrail_id\") == nil)")
	}
	first := []SlopLine{SlopLine{Number: 1, Text: "def test_demo():"}}
	if len(grillRewardRows("tests/test_demo.py", text, first, []RewardHunk{})) != 0 {
		t.Fatal("assert failed: len(grillRewardRows(\"tests/test_demo.py\", text, first, []RewardHunk{})) != 0")
	}
}
