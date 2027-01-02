package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_ImpactTransfer_TransferValidatesTheExactIssueAndExpiryBoundariesAndRejectsUnknownFields(t *testing.T) {
	receipt, err := jsonx.Parse(`{"assertions":2,"version":1,"confirmed":1,"green":1,"threshold":1,"issued":100,"expires":604900,"lane":"backend","lesson":"state-invariants","receipt":"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef","signature":"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"}`)
	if err != nil {
		t.Fatal(err)
	}
	if err := transferValidate(receipt, 100); err != nil {
		t.Fatal(err)
	}
	if err := transferValidate(receipt, 604899); err != nil {
		t.Fatal(err)
	}
	if rt.TryUnit(transferValidate(receipt, 99)).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(transferValidate(receipt, 99)).Err == nil")
	}
	if rt.TryUnit(transferValidate(receipt, 604900)).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(transferValidate(receipt, 604900)).Err == nil")
	}
	if rt.TryUnit(transferValidate(tourPut(receipt, "extra", jsonx.Value{}), 101)).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(transferValidate(tourPut(receipt, \"extra\", jsonx.Value{}), 101)).Err == nil")
	}
	if rt.TryUnit(transferValidate(tourPut(receipt, "threshold", jsonx.Bool(true)), 101)).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(transferValidate(tourPut(receipt, \"threshold\", jsonx.Bool(true)), 101)).Err == nil")
	}
	if rt.TryUnit(transferValidate(tourPut(receipt, "issued", cockpitNum(101)), 101)).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(transferValidate(tourPut(receipt, \"issued\", cockpitNum(101)), 101)).Err == nil")
	}
}
