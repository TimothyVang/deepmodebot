package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
)

func Test_CiReceipt_FullCIAcceptsOnlyASuccessfulReceiptForTheSameRootAndExactFingerprint(t *testing.T) {
	value, err := jsonx.Parse(`{"version":1,"root":"/repo","mode":"full","success":true,"fingerprint":"abc"}`)
	if err != nil {
		t.Fatal(err)
	}
	if !ciReceiptValid(value, "/repo", "abc") {
		t.Fatal("assert failed: !ciReceiptValid(value, \"/repo\", \"abc\")")
	}
	if ciReceiptValid(value, "/repo", "changed") {
		t.Fatal("assert failed: ciReceiptValid(value, \"/repo\", \"changed\")")
	}
	if ciReceiptValid(value, "/other", "abc") {
		t.Fatal("assert failed: ciReceiptValid(value, \"/other\", \"abc\")")
	}
	partial, err := jsonx.Parse(`{"version":1,"root":"/repo","mode":"partial","success":true,"fingerprint":"abc"}`)
	if err != nil {
		t.Fatal(err)
	}
	if ciReceiptValid(partial, "/repo", "abc") {
		t.Fatal("assert failed: ciReceiptValid(partial, \"/repo\", \"abc\")")
	}
}
