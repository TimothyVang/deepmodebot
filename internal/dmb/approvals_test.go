package dmb

import (
	"encoding/hex"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_Approvals_ApprovalHistoryIsAppendOnlyAndObjectKeyOrderIsIrrelevant(t *testing.T) {
	found := parseLedger(`{"approved":{"a":"1"},"history":[{"a":1,"b":2}]}`)
	if found == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	found2 := parseLedger(`{"approved":{},"history":[{"b":2,"a":1}]}`)
	if found2 == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	found3 := parseLedger(`{"approved":{},"history":[{"b":2,"a":1},2]}`)
	if found3 == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if !rt.Equal(trustProblem(*found2, *found), new("rules-ledger-edited")) {
		t.Fatal("assert failed: !rt.Equal(trustProblem(*found2, *found), new(\"rules-ledger-edited\"))")
	}
	if trustProblem(*found3, *found) != nil {
		t.Fatal("assert failed: trustProblem(*found3, *found) != nil")
	}
	if !rt.Equal(trustProblem(*found, *found3), new("rules-ledger-rollback")) {
		t.Fatal("assert failed: !rt.Equal(trustProblem(*found, *found3), new(\"rules-ledger-rollback\"))")
	}
	if parseLedger(`{"approved":{},"history":[],"links":false}`) != nil {
		t.Fatal("assert failed: parseLedger(`{\"approved\":{},\"history\":[],\"links\":false}`) != nil")
	}
}

func Test_Approvals_ConventionApprovalBindsTheKeyAndExactContent(t *testing.T) {
	entry := MemoryEntry{Key: "demo", Kind: "convention", Content: "use tabs", Priority: 2}
	var approvals rt.Map[string, string]
	if !conventionAllowed(nil, entry) {
		t.Fatal("assert failed: !conventionAllowed(nil, entry)")
	}
	if conventionAllowed(new(rt.Clone(approvals)), entry) {
		t.Fatal("assert failed: conventionAllowed(new(rt.Clone(approvals)), entry)")
	}
	approvals.Insert("memory:demo", hex.EncodeToString(rt.SHA256([]byte("use tabs"))))
	if !conventionAllowed(new(rt.Clone(approvals)), entry) {
		t.Fatal("assert failed: !conventionAllowed(new(rt.Clone(approvals)), entry)")
	}
	entry.Content = "use spaces"
	if conventionAllowed(new(approvals), entry) {
		t.Fatal("assert failed: conventionAllowed(new(approvals), entry)")
	}
}
