package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_RulesCheck_RulesCheckProposalsAndMemoryChangesAreAdvisoryWhileRuleDriftBlocks(t *testing.T) {
	var rows []RuleFinding
	v, err := jsonx.Parse(`{"kind":"proposal","item":"AGENTS.md"}`)
	if err != nil {
		t.Fatal(err)
	}
	rows = append(rows, rulesChangeFinding(v))
	v2, err := jsonx.Parse(`{"kind":"new","item":"memory:a"}`)
	if err != nil {
		t.Fatal(err)
	}
	rows = append(rows, rulesChangeFinding(v2))
	if !(rows[0].Rule == "rules-proposal-pending" && rows[1].Rule == "rules-memory-pending") {
		t.Fatal("assert failed: !(rows[0].Rule == \"rules-proposal-pending\" && rows[1].Rule == \"rules-memory-pending\")")
	}
	v3, ok := rulesCheckEnd(".", true, rows).Get("ok")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v3.AsBool(), new(true)) {
		t.Fatal("assert failed: !rt.Equal(v3.AsBool(), new(true))")
	}
	v4, err := jsonx.Parse(`{"kind":"edit","item":"AGENTS.md","added":2,"removed":1,"id":"abc","summary":"fix"}`)
	if err != nil {
		t.Fatal(err)
	}
	rows = append(rows, rulesChangeFinding(v4))
	if rows[2].Message != "Unapproved rule change [abc] (edit, +2 -1) \"fix\"" {
		t.Fatal("assert failed: rows[2].Message != \"Unapproved rule change [abc] (edit, +2 -1) \\\"fix\\\"\"")
	}
	v5, ok2 := rulesCheckEnd(".", true, rows).Get("ok")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v5.AsBool(), new(false)) {
		t.Fatal("assert failed: !rt.Equal(v5.AsBool(), new(false))")
	}
}

func Test_RulesCheck_RulesStatusOrdersItemsTracksLatestApprovalsAndSeparatesProposals(t *testing.T) {
	ledger, err := jsonx.Parse(`{"approved":{"b":"hash","c":"hash"},"history":[{"action":"init","at":"1","items":["b","c"]},{"action":"approve","at":"2","item":"b"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	v, err := jsonx.Parse(`[{"kind":"edit","item":"b","id":"x"},{"kind":"new","item":"a","id":"y"},{"kind":"proposal","item":"z"},{"kind":"edit","item":"b","id":"w"}]`)
	if err != nil {
		t.Fatal(err)
	}
	if !v.IsList() {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	items := v.Items()
	report := RuleStatus{Root: ".", Problem: "", Enabled: true}
	var changes []jsonx.Value
	for i := range len(items) {
		changes = append(changes, items[i])
	}
	rulesStatusRows(ledger, changes, &report)
	if !(len(report.Items) == 3 && report.Pending == 4 && len(report.Proposals) == 1) {
		t.Fatal("assert failed: !(len(report.Items) == 3 && report.Pending == 4 && len(report.Proposals) == 1)")
	}
	if !(report.Items[0].State == "new" && report.Items[0].Item == "a") {
		t.Fatal("assert failed: !(report.Items[0].State == \"new\" && report.Items[0].Item == \"a\")")
	}
	if !(report.Items[1].ApprovedAt == "2" && report.Items[1].Pending == 2 && report.Items[1].Ids[1] == "w") {
		t.Fatal("assert failed: !(report.Items[1].ApprovedAt == \"2\" && report.Items[1].Pending == 2 && report.Items[1].Ids[1] == \"w\")")
	}
	if !(report.Items[2].ApprovedAt == "1" && report.Items[2].State == "approved") {
		t.Fatal("assert failed: !(report.Items[2].ApprovedAt == \"1\" && report.Items[2].State == \"approved\")")
	}
}
