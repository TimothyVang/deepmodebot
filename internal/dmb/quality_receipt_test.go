package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_QualityReceipt_QualityReceiptsSortPathsAndEscapeNonBMPCharactersLikeRust(t *testing.T) {
	files := []string{"café📦.rs", "a.rs"}
	if cqReceiptDigest("tree", "scan", false, "main", files) != "c20d66703543d69a3c83e67a549fb5540570f66dc42f0d8a40bdd5c810c3444e" {
		t.Fatal("assert failed: cqReceiptDigest(\"tree\", \"scan\", false, \"main\", files) != \"c20d66703543d69a3c83e67a549fb5540570f66dc42f0d8a40bdd5c810c3444e\"")
	}
	if cqJSONAscii("\n\\\"\x01") != `"\n\\\"\u0001"` {
		t.Fatal("assert failed: cqJSONAscii(\"\\n\\\\\\\"\\x01\") != `\"\\n\\\\\\\"\\u0001\"`")
	}
}

func Test_QualityReceipt_QualityReceiptDistinguishesMissingAndDamagedState(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Clock = sys.FixedClock()
	root := "/repo"
	if err := h.Fs.MakeDirAll(root); err != nil {
		t.Fatal(err)
	}
	missing, bad := cqLoadReceipt(h, root)
	if !(missing == nil && !bad) {
		t.Fatal("assert failed: !(missing == nil && !bad)")
	}
	diff := cqCompare([]CqFunction{}, []CqFunction{})
	diff.FilesCompared = []string{"b.rs", "a.rs"}
	receipt, err := cqWriteReceipt(h, root, diff, "diff", true, "tree")
	if err != nil {
		t.Fatal(err)
	}
	saved, invalid := cqLoadReceipt(h, root)
	if saved == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if !(!invalid && saved.FilesCompared[0] == "a.rs" && saved.ReceiptSha256 == receipt.ReceiptSha256) {
		t.Fatal("assert failed: !(!invalid && saved.FilesCompared[0] == \"a.rs\" && saved.ReceiptSha256 == receipt.ReceiptSha256)")
	}
	receipt.Staged = false
	v, err := cqStateDir(h, root, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(nativeJoin(v, "receipt.json"), jsonx.Encode(receipt)); err != nil {
		t.Fatal(err)
	}
	changed, rejected := cqLoadReceipt(h, root)
	if !(changed == nil && rejected) {
		t.Fatal("assert failed: !(changed == nil && rejected)")
	}
}

func Test_QualityReceipt_QualityAcknowledgementsValidateAllEntriesAndDiscardTheBatchOnError(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	v, err := cqStateDir(h, "/repo", true)
	if err != nil {
		t.Fatal(err)
	}
	path := nativeJoin(v, "acks.json")
	raw := `{"acks":{"src/x.rs::f":{"fn_key":"src/x.rs::f","metrics":{"cognitive":1,"cyclomatic":2,"exits":3,"nesting":4,"npath":5},"reason":"Keep parser branches in sync","ack_sha256":"ba2b8854ec5e5619c9e0ac3efb341eedbbfdad3b073b05245320dcbba024cb0a"}}}`
	if err := h.Fs.WriteText(path, raw); err != nil {
		t.Fatal(err)
	}
	valid, bad := cqAcks(h, "/repo")
	if bad {
		t.Fatal("assert failed: bad")
	}
	v2, ok := valid.Get("src/x.rs::f")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if v2.Metrics.Npath != 5 {
		t.Fatal("assert failed: v2.Metrics.Npath != 5")
	}
	if err := h.Fs.WriteText(path, rt.Replace(raw, "\"acks\":{", `"acks":{"wrong":{},`)); err != nil {
		t.Fatal(err)
	}
	discarded, invalid := cqAcks(h, "/repo")
	if !(invalid && discarded.Len() == 0) {
		t.Fatal("assert failed: !(invalid && discarded.Len() == 0)")
	}
	v3, err := cqValidateReason("  Keep   parser  branches in sync ")
	if err != nil {
		t.Fatal(err)
	}
	if v3 != "Keep parser branches in sync" {
		t.Fatal("assert failed: v3 != \"Keep parser branches in sync\"")
	}
	if rt.Try(cqValidateReason("refactor later...")).Err == nil {
		t.Fatal("assert failed: rt.Try(cqValidateReason(\"refactor later...\")).Err == nil")
	}
	if rt.Try(cqValidateReason("reason reason REASON")).Err == nil {
		t.Fatal("assert failed: rt.Try(cqValidateReason(\"reason reason REASON\")).Err == nil")
	}
}
