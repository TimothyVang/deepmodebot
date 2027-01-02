package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_HTTPCatalog_HTTPCatalogFiltersProvidersAndAdvertisesOnlyConnectedModels(t *testing.T) {
	rows := []ProviderSummary{ProviderSummary{ID: "a", Name: "Example", LoginKind: "oauth", Connected: true, DefaultModel: "one"}, ProviderSummary{ID: "b", Name: "Other", LoginKind: "none", Connected: true, Models: []string{"two", "three"}, DefaultModel: "ignored"}, ProviderSummary{ID: "c", Name: "Offline", LoginKind: "none", Models: []string{"four"}}}
	filtered, err := jsonx.Parse(httpProviderPayload(rows, "  EXAMP  "))
	if err != nil {
		t.Fatal(err)
	}
	v, ok := filtered.Get("total")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if rt.Or(v.AsInt64(), 0) != 1 {
		t.Fatal("assert failed: rt.Or(v.AsInt64(), 0) != 1")
	}
	models := httpModelPayload(rows, 123)
	if !(strings.Contains(models, "a/one") && strings.Contains(models, "b/two") && strings.Contains(models, "b/three")) {
		t.Fatal("assert failed: !(strings.Contains(models, \"a/one\") && strings.Contains(models, \"b/two\") && strings.Contains(models, \"b/three\"))")
	}
	if !(!strings.Contains(models, "ignored") && !strings.Contains(models, "c/four")) {
		t.Fatal("assert failed: !(!strings.Contains(models, \"ignored\") && !strings.Contains(models, \"c/four\"))")
	}
	v2, err := jsonx.Parse(models)
	if err != nil {
		t.Fatal(err)
	}
	if !v2.IsObject() {
		t.Fatal("assert failed: !v2.IsObject()")
	}
}

func Test_HTTPCatalog_HTTPCatalogDashboardSumsRunsAndCountsPassedGates(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	db, err := openDB(":memory:", false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		SqliteClose(db)
	}()
	if err := execute(db, "CREATE TABLE threads(id TEXT); INSERT INTO threads VALUES('abc'); CREATE TABLE runs(status TEXT,total_tokens INTEGER); INSERT INTO runs VALUES('error',3),('success',7); CREATE TABLE gate_verdicts(ok INTEGER); INSERT INTO gate_verdicts VALUES(1),(0),(1)"); err != nil {
		t.Fatal(err)
	}
	stats := httpDashboard(db)
	if !(stats.TotalThreads == 1 && stats.TotalDatasets == 0) {
		t.Fatal("assert failed: !(stats.TotalThreads == 1 && stats.TotalDatasets == 0)")
	}
	if !(stats.TotalRuns == 2 && stats.FailedRuns == 1 && stats.TotalTokens == 10) {
		t.Fatal("assert failed: !(stats.TotalRuns == 2 && stats.FailedRuns == 1 && stats.TotalTokens == 10)")
	}
	if !(stats.TotalGates == 3 && stats.PassedGates == 2) {
		t.Fatal("assert failed: !(stats.TotalGates == 3 && stats.PassedGates == 2)")
	}
}

func Test_HTTPCatalog_HTTPCatalogAssistantAndHarnessMetadataIsJSONEscaped(t *testing.T) {
	cfg := StudioConfig{
		DefaultHarness:   "test\"",
		UseSubscription:  false,
		BindAddr:         "127.0.0.1:8765",
		AllowedHarnesses: []string{"agy", "claude", "codex", "omp", "direct"},
		HarnessPriority:  []string{"agy", "claude", "codex", "omp", "direct"},
		DefaultSandbox:   "worktree",
		MaxIterations:    8,
		MaxRejections:    12,
		StallLimit:       3,
	}
	assistant := httpAssistantPayload(cfg, "now")
	v, err := jsonx.Parse(assistant)
	if err != nil {
		t.Fatal(err)
	}
	if !v.IsList() {
		t.Fatal("assert failed: !v.IsList()")
	}
	if !strings.Contains(assistant, "\"subscription_first\":false") {
		t.Fatal("assert failed: !strings.Contains(assistant, \"\\\"subscription_first\\\":false\")")
	}
	list := httpHarnessPayload(cfg, []Harness{Harness{ID: "direct", Label: "Direct", Binary: "", Installed: true, Allowed: true, Mode: "provider-gateway"}})
	v2, err := jsonx.Parse(list)
	if err != nil {
		t.Fatal(err)
	}
	if !v2.IsObject() {
		t.Fatal("assert failed: !v2.IsObject()")
	}
	if !(!strings.Contains(list, "\"binary\"") && strings.Contains(list, "\"supports_fs\":true")) {
		t.Fatal("assert failed: !(!strings.Contains(list, \"\\\"binary\\\"\") && strings.Contains(list, \"\\\"supports_fs\\\":true\"))")
	}
}
