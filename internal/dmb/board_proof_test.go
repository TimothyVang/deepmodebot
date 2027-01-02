package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_BoardProof_BoardProofVerifiesArtifactReceiptsAgainstTheOriginalTreeAndCurrentFile(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/result.txt", "abc"); err != nil {
		t.Fatal(err)
	}
	v, err := jsonx.Parse("[]")
	if err != nil {
		t.Fatal(err)
	}
	row := BoardSpec{
		ID:              "S1",
		Title:           "report",
		ProofKind:       "artifact",
		ProofCmd:        "./result.txt",
		Status:          "verified",
		Score:           100,
		VerifiedTreeSha: "tree",
		Subchecks:       v,
		GapTo100:        "",
		NextAction:      "",
		BlockEvidence:   "",
		BlockUnblock:    "",
		Rounds:          1,
	}
	receipt := `{"artifact":"result.txt","artifact_sha256":"ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"}`
	hash := "b5c203515c31c9f13c27f0dd1147866c9c0cc52eec332dfbb58b170a2be42064"
	if boardProofStatus(h, "/repo", "demo", row, receipt, hash, "tree") != "fresh" {
		t.Fatal("assert failed: boardProofStatus(h, \"/repo\", \"demo\", row, receipt, hash, \"tree\") != \"fresh\"")
	}
	if boardProofStatus(h, "/repo", "demo", row, receipt, hash, "changed") != "stale" {
		t.Fatal("assert failed: boardProofStatus(h, \"/repo\", \"demo\", row, receipt, hash, \"changed\") != \"stale\"")
	}
	if boardProofStatus(h, "/repo", "other", row, receipt, hash, "tree") != "tampered" {
		t.Fatal("assert failed: boardProofStatus(h, \"/repo\", \"other\", row, receipt, hash, \"tree\") != \"tampered\"")
	}
	if err := h.Fs.WriteText("/repo/result.txt", "updated"); err != nil {
		t.Fatal(err)
	}
	if boardProofStatus(h, "/repo", "demo", row, receipt, hash, "tree") != "stale" {
		t.Fatal("assert failed: boardProofStatus(h, \"/repo\", \"demo\", row, receipt, hash, \"tree\") != \"stale\"")
	}
	row.ProofCmd = "different.txt"
	changed := boardReceiptDigest("demo", row, receipt)
	if boardProofStatus(h, "/repo", "demo", row, receipt, changed, "tree") != "tampered" {
		t.Fatal("assert failed: boardProofStatus(h, \"/repo\", \"demo\", row, receipt, changed, \"tree\") != \"tampered\"")
	}
	row.Score = 0
	row.Status = "open"
	if boardProofStatus(h, "/repo", "demo", row, "", "", "tree") != "open" {
		t.Fatal("assert failed: boardProofStatus(h, \"/repo\", \"demo\", row, \"\", \"\", \"tree\") != \"open\"")
	}
	row.Status = "blocked"
	row.BlockEvidence = "not available"
	if boardProofStatus(h, "/repo", "demo", row, "", "", "tree") != "tampered" {
		t.Fatal("assert failed: boardProofStatus(h, \"/repo\", \"demo\", row, \"\", \"\", \"tree\") != \"tampered\"")
	}
	row.BlockUnblock = "restore fixture"
	if boardProofStatus(h, "/repo", "demo", row, "", "", "tree") != "blocked" {
		t.Fatal("assert failed: boardProofStatus(h, \"/repo\", \"demo\", row, \"\", \"\", \"tree\") != \"blocked\"")
	}
}

func Test_BoardProof_BoardProofLocksSubcheckDefinitionsAndRequiresMatchingEvidence(t *testing.T) {
	raw, err := jsonx.Parse(`[{"id":"1","label":"quote \"a\"","passed":true,"proof_kind":"cmd","proof_cmd":"build"}]`)
	if err != nil {
		t.Fatal(err)
	}
	checks, err := jsonx.Decode[[]BoardCheck](raw.Encode())
	if err != nil {
		t.Fatal(err)
	}
	lock := "run\nSUBCHECKS:[[\"1\",\"quote \\\"a\\\"\",\"cmd\",\"build\"]]"
	if boardLockedProof("run", checks) != lock {
		t.Fatal("assert failed: boardLockedProof(\"run\", checks) != lock")
	}
	if boardLockedProof("run", []BoardCheck{}) != "run" {
		t.Fatal("assert failed: boardLockedProof(\"run\", []BoardCheck{}) != \"run\"")
	}
	receipt := `{"subchecks":[{"id":"1","kind":"cmd","cmd":"build","output_sha256":"ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"}]}`
	if !boardReceiptEvidence(raw, receipt) {
		t.Fatal("assert failed: !boardReceiptEvidence(raw, receipt)")
	}
	if boardReceiptEvidence(raw, "{}") {
		t.Fatal("assert failed: boardReceiptEvidence(raw, \"{}\")")
	}
	if boardReceiptEvidence(raw, rt.Replace(receipt, "build", "other")) {
		t.Fatal("assert failed: boardReceiptEvidence(raw, rt.Replace(receipt, \"build\", \"other\"))")
	}
	if boardReceiptEvidence(raw, rt.Replace(receipt, "ba78", "")) {
		t.Fatal("assert failed: boardReceiptEvidence(raw, rt.Replace(receipt, \"ba78\", \"\"))")
	}
	checks[0].Passed = false
	if boardLockedProof("run", checks) != lock {
		t.Fatal("assert failed: boardLockedProof(\"run\", checks) != lock")
	}
	v, err := jsonx.Parse(jsonx.Encode(checks))
	if err != nil {
		t.Fatal(err)
	}
	if boardReceiptEvidence(v, receipt) {
		t.Fatal("assert failed: boardReceiptEvidence(v, receipt)")
	}
}

func Test_BoardProof_BoardProofRejectsSymlinkTargetsAndResolvedEscapes(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/repo-other"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/report", "ok"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.Symlink("/repo/report", "/repo/alias"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.Symlink("/repo-other", "/repo/link"); err != nil {
		t.Fatal(err)
	}
	v, _ := boardContained(h, "/repo", "alias")
	if v != "" {
		t.Fatal("assert failed: v != \"\"")
	}
	v2, _ := boardContained(h, "/repo", "link/file")
	if v2 != "" {
		t.Fatal("assert failed: v2 != \"\"")
	}
	v3, _ := boardContained(h, "/repo", "../repo-other/file")
	if v3 != "" {
		t.Fatal("assert failed: v3 != \"\"")
	}
	if boardNormalizeTarget(h, "/repo", "././report") != "report" {
		t.Fatal("assert failed: boardNormalizeTarget(h, \"/repo\", \"././report\") != \"report\"")
	}
}
