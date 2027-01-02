package main

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_QualityGate_EditingAReceiptFieldKeepsItsOriginalDigestAndOtherFields(t *testing.T) {
	original, err := parse(`{"mode":"diff","receipt_sha256":"old","staged":true}`)
	if err != nil {
		t.Fatal(err)
	}
	v, err := parse("\"changed\"")
	if err != nil {
		t.Fatal(err)
	}
	edited, err := gateEdit(original, "mode", v)
	if err != nil {
		t.Fatal(err)
	}
	v2, err := parse(`{"mode":"changed","receipt_sha256":"old","staged":true}`)
	if err != nil {
		t.Fatal(err)
	}
	if !equivalent(edited, v2) {
		t.Fatal("assert failed: !equivalent(edited, v2)")
	}
	if rt.Try(gateEdit(original, "unknown", jsonx.Value{})).Err == nil {
		t.Fatal("assert failed: rt.Try(gateEdit(original, \"unknown\", jsonx.Value{})).Err == nil")
	}
}
