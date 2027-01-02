package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_ProviderCustom_CustomProviderDiscoveryReadsModelsYmlAliasesNestedHeadersAndModelMetadata(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	if err := h.Fs.MakeDirAll("/fixture"); err != nil {
		t.Fatal(err)
	}
	cfg := StudioConfig{
		OmpAgentDir:      new("/fixture"),
		BindAddr:         "127.0.0.1:8765",
		UseSubscription:  true,
		DefaultHarness:   "auto",
		AllowedHarnesses: []string{"agy", "claude", "codex", "omp", "direct"},
		HarnessPriority:  []string{"agy", "claude", "codex", "omp", "direct"},
		DefaultSandbox:   "worktree",
		MaxIterations:    8,
		MaxRejections:    12,
		StallLimit:       3,
	}
	if providerCustom(h, cfg).Len() != 0 {
		t.Fatal("assert failed: providerCustom(h, cfg).Len() != 0")
	}
	if err := h.Fs.WriteText("/fixture/models.yml", `providers:
  fixture:
    baseUrl: http://127.0.0.1:3333/v1///
    api: openai-completions
    apiKey: local-dummy-key
    authHeader: true
    headers:
      X-Local-Test: 'fixture #tag' # comment
    models:
      - id: notes
        name: Notes
      - {id: draft}
`); err != nil {
		t.Fatal(err)
	}
	entries := providerCustom(h, cfg)
	entry, ok := entries.GetClone("fixture")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !entry.AuthHeader {
		t.Fatal("assert failed: !entry.AuthHeader")
	}
	v, ok2 := entry.Headers.Get("X-Local-Test")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if v != "fixture #tag" {
		t.Fatal("assert failed: v != \"fixture #tag\"")
	}
	if !(len(entry.Models) == 2 && entry.Models[0].Name == "Notes") {
		t.Fatal("assert failed: !(len(entry.Models) == 2 && entry.Models[0].Name == \"Notes\")")
	}
	base, dialect, model := providerDefaults(jsonx.Value{}, entries, "fixture")
	if !(base == "http://127.0.0.1:3333/v1" && dialect == "openai-completions" && model == "notes") {
		t.Fatal("assert failed: !(base == \"http://127.0.0.1:3333/v1\" && dialect == \"openai-completions\" && model == \"notes\")")
	}
	row := ProviderSummary{ID: "fixture", Name: "fixture (omp models.yml)", LoginKind: "api-key"}
	providerApplyCustom(h, &row, entry)
	if row.Accounts[0].Identity != "models.yml:fixture" {
		t.Fatal("assert failed: row.Accounts[0].Identity != \"models.yml:fixture\"")
	}
	if !(row.Models[1] == "draft" && rt.Equal(row.Custom, new(true))) {
		t.Fatal("assert failed: !(row.Models[1] == \"draft\" && rt.Equal(row.Custom, new(true)))")
	}
	json := jsonx.Encode(row)
	if !(!strings.Contains(json, "local-dummy-key") && !strings.Contains(json, "#tag")) {
		t.Fatal("assert failed: !(!strings.Contains(json, \"local-dummy-key\") && !strings.Contains(json, \"#tag\"))")
	}
}

func Test_ProviderCustom_CustomProvidersPreserveBuiltInLoginAndDistinguishEnvironmentAndCommandKeys(t *testing.T) {
	h := &Host{}
	h.Env = sys.NewEnv()
	entries, err := providerParseModels("providers: {openai: {base_url: 'https://example.invalid/', api_key: DEMO_KEY2, models: [{id: v2}]}}")
	if err != nil {
		t.Fatal(err)
	}
	row := ProviderSummary{ID: "openai", Name: "OpenAI", LoginKind: "oauth", EnvVars: []string{"OPENAI_API_KEY"}}
	entry, ok := entries.GetClone("openai")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	providerApplyCustom(h, &row, entry)
	if !(row.Name == "OpenAI" && row.LoginKind == "oauth" && row.DefaultModel == "v2") {
		t.Fatal("assert failed: !(row.Name == \"OpenAI\" && row.LoginKind == \"oauth\" && row.DefaultModel == \"v2\")")
	}
	if !(len(row.Accounts) == 0 && row.EnvVars[1] == "DEMO_KEY2") {
		t.Fatal("assert failed: !(len(row.Accounts) == 0 && row.EnvVars[1] == \"DEMO_KEY2\")")
	}
	h.Env.Set("DEMO_KEY2", "test-value")
	providerApplyCustom(h, &row, entry)
	if !(len(row.Accounts) == 1 && len(row.EnvVars) == 2) {
		t.Fatal("assert failed: !(len(row.Accounts) == 1 && len(row.EnvVars) == 2)")
	}
	providerApplyCustom(h, &row, CustomProviderEntry{APIKey: "!ignored"})
	if len(row.Accounts) != 1 {
		t.Fatal("assert failed: len(row.Accounts) != 1")
	}
	if !(providerEnvName("_A9") && !providerEnvName("0A") && !providerEnvName("lower")) {
		t.Fatal("assert failed: !(providerEnvName(\"_A9\") && !providerEnvName(\"0A\") && !providerEnvName(\"lower\"))")
	}
}

func Test_ProviderCustom_CustomProviderDiscoveryRejectsMalformedEntriesWithoutKeepingPartialResults(t *testing.T) {
	for _, text := range []string{"providers:\n  ok: {}\n  bad: {models: [string]}", "providers:\n  bad:\n    base_url: first\n    baseUrl: second", "providers: {bad: {headers: [name]}}", "providers: {bad: {authHeader: maybe}}", "providers: {bad: {models: [{id: x}]}"} {
		if rt.Try(providerParseModels(text)).Err == nil {
			t.Fatal("assert failed: rt.Try(providerParseModels(text)).Err == nil")
		}
	}
}
