package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_DlStatsBudget_ForwardPassBudgetReopensExistingTotalsAndRecordsSpendRefundHistory(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Clock = sys.FixedClock()
	dir := "/.scratch/wsp"
	first, err := dlBudget(h, []string{dir, "init", "--total", "1"})
	if err != nil {
		t.Fatal(err)
	}
	if first != `{"remaining":1,"total":1,"used":0}` {
		t.Fatal("assert failed: first != `{\"remaining\":1,\"total\":1,\"used\":0}`")
	}
	v, err := dlBudget(h, []string{dir, "spend", "--kind", "eval", "--note", "trial"})
	if err != nil {
		t.Fatal(err)
	}
	if v != `{"remaining":0,"spent":1}` {
		t.Fatal("assert failed: v != `{\"remaining\":0,\"spent\":1}`")
	}
	if rt.Try(dlBudget(h, []string{dir, "spend", "--total", "20"})).Err == nil {
		t.Fatal("assert failed: rt.Try(dlBudget(h, []string{dir, \"spend\", \"--total\", \"20\"})).Err == nil")
	}
	v2, err := dlBudget(h, []string{dir, "refund", "--note", "retry"})
	if err != nil {
		t.Fatal(err)
	}
	if v2 != `{"refunded":true,"remaining":1}` {
		t.Fatal("assert failed: v2 != `{\"refunded\":true,\"remaining\":1}`")
	}
	if rt.Try(dlBudget(h, []string{dir, "refund"})).Err == nil {
		t.Fatal("assert failed: rt.Try(dlBudget(h, []string{dir, \"refund\"})).Err == nil")
	}
	v3, err := dlBudget(h, []string{dir})
	if err != nil {
		t.Fatal(err)
	}
	if v3 != first {
		t.Fatal("assert failed: v3 != first")
	}
	path := nativeJoin(dir, "budget.json")
	state, err := dlOpenBudget(h, dir, path, 99)
	if err != nil {
		t.Fatal(err)
	}
	if !(len(state.Log) == 2 && boardDisplay(state.Log[0], "kind", "") == "eval") {
		t.Fatal("assert failed: !(len(state.Log) == 2 && boardDisplay(state.Log[0], \"kind\", \"\") == \"eval\")")
	}
	if !(boardDisplay(state.Log[0], "note", "") == "trial" && boardDisplay(state.Log[1], "refund", "") == "retry") {
		t.Fatal("assert failed: !(boardDisplay(state.Log[0], \"note\", \"\") == \"trial\" && boardDisplay(state.Log[1], \"refund\", \"\") == \"retry\")")
	}
	if err := h.Fs.WriteText(path, "bad"); err != nil {
		t.Fatal(err)
	}
	if rt.Try(dlBudget(h, []string{dir})).Err == nil {
		t.Fatal("assert failed: rt.Try(dlBudget(h, []string{dir})).Err == nil")
	}
	v4, err := h.Fs.ReadText(path)
	if err != nil {
		t.Fatal(err)
	}
	if v4 != "bad" {
		t.Fatal("assert failed: v4 != \"bad\"")
	}
}
