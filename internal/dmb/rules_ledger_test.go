package dmb

import (
	"slices"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_RulesLedger_RuleLedgerComparesApprovalMapsAgainstTheNamedCommittedBase(t *testing.T) {
	blob := rulesBytes(`{"approved":{"a":"abc"},"history":[]}`)
	value, err := rulesParse(blob)
	if err != nil {
		t.Fatal(err)
	}
	v, _ := rulesApproved(value).Get("a")
	if v != "abc" {
		t.Fatal("assert failed: v != \"abc\"")
	}
	if rulesProblem(value, new(slices.Clone(blob)), "HEAD") != nil {
		t.Fatal("assert failed: rulesProblem(value, new(slices.Clone(blob)), \"HEAD\") != nil")
	}
	changed, err := rulesParse(rulesBytes(`{"approved":{},"history":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	if rulesProblem(changed, new(blob), "HEAD") == nil {
		t.Fatal("assert failed: rulesProblem(changed, new(blob), \"HEAD\") == nil")
	}
	if rt.Try(rulesParse(rulesBytes(`{"approved":{},"history":[],"links":null}`))).Err == nil {
		t.Fatal("assert failed: rt.Try(rulesParse(rulesBytes(`{\"approved\":{},\"history\":[],\"links\":null}`))).Err == nil")
	}
}
