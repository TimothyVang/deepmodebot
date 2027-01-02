package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_Gap_ResearchLedgerDefaultsPreserveOlderClaimsWithoutOptionalFields(t *testing.T) {
	ledger, err := gapDecode(`{"schema_version":1,"slug":"demo","root":"repo","question":"why","as_of":"now","claims":[{"id":"C1","claim":"test","evidence_tier":"measured","primary_receipt":"a","receipt_kind":"file","disconfirmation_probe":"check","disconfirmation_result":"survived"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if ledger.Claims[0].CurationStatus != "raw" {
		t.Fatal("assert failed: ledger.Claims[0].CurationStatus != \"raw\"")
	}
	if !gapActive(ledger.Claims[0]) {
		t.Fatal("assert failed: !gapActive(ledger.Claims[0])")
	}
	body := gapEncode(ledger)
	if !(!strings.Contains(body, "specific_to_reference") && !strings.Contains(body, "question_id")) {
		t.Fatal("assert failed: !(!strings.Contains(body, \"specific_to_reference\") && !strings.Contains(body, \"question_id\"))")
	}
	v, err := gapDecode(body)
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Claims) != 1 {
		t.Fatal("assert failed: len(v.Claims) != 1")
	}
	if rt.Try(gapDecode("{}")).Err == nil {
		t.Fatal("assert failed: rt.Try(gapDecode(\"{}\")).Err == nil")
	}
}
