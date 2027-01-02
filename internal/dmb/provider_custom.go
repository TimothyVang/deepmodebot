package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type CustomModelDef struct {
	ID   string
	Name string
}

// This internal representation can contain private data. Never derive a
// serializer for it. Only ProviderSummary is sent to list and HTTP clients.
type CustomProviderEntry struct {
	BaseURL    string
	API        string
	APIKey     string
	AuthHeader bool
	Headers    rt.Map[string, string]
	Models     []CustomModelDef
}

func providerEnvName(s string) bool {
	if s == "" {
		return false
	}
	for i := range len(s) {
		b := s[i]
		if b == 95 || b >= 65 && b <= 90 || i > 0 && b >= 48 && b <= 57 {
			continue
		}
		return false
	}
	return true
}

func providerCustomDefaults(entry CustomProviderEntry) (string, string, string) {
	end := len(entry.BaseURL)
	for end > 0 && entry.BaseURL[end-1] == 47 {
		end--
	}
	var first string
	if len(entry.Models) == 0 {
		first = ""
	} else {
		first = entry.Models[0].ID
	}
	return entry.BaseURL[:end], entry.API, first
}

func providerDefaults(catalog jsonx.Value, custom rt.Map[string, CustomProviderEntry], id string) (string, string, string) {
	v, v2 := custom.GetClone(id)
	if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
		return providerCustomDefaults(result.Value)
	}
	data, _ := catalog.Get("providers")
	v4 := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "id", B: cockpitStr(id)}})
	v3, _ := data.Get(id)
	row := providerSummary(v4, v3)
	return row.BaseURL, row.APIDialect, row.DefaultModel
}

func providerCustom(h *Host, cfg StudioConfig) rt.Map[string, CustomProviderEntry] {
	dir := rt.Or(cfg.OmpAgentDir, "")
	if dir == "" {
		return rt.Map[string, CustomProviderEntry]{}
	}
	raw, err := h.Fs.ReadText(nativeJoin(dir, "models.yml"))
	if err != nil {
		return rt.Map[string, CustomProviderEntry]{}
	}
	v, _ := providerParseModels(raw)
	return v
}

func providerScalarField(row jsonx.Value, key, alias string) (string, error) {
	name := key
	if !(alias == "") && row.Lookup(alias) != nil {
		if row.Lookup(key) != nil {
			return "", DbError{Message: "duplicate provider field"}
		}
		name = alias
	}
	value, ok := row.Get(name)
	if !ok {
		return "", nil
	}
	if value.IsString() {
		s := value.Text()
		return s, nil
	}
	if value.IsBool() {
		b := value.Truth()
		if b {
			return "true", nil
		}
		return "false", nil
	}
	if value.AsFloat() != nil {
		return value.Encode(), nil
	}
	return "", DbError{Message: "invalid provider string"}
}

func providerEntry(row jsonx.Value) (CustomProviderEntry, error) {
	if !row.IsObject() {
		return CustomProviderEntry{}, DbError{Message: "invalid provider entry"}
	}
	v, err := providerScalarField(row, "base_url", "baseUrl")
	if err != nil {
		return CustomProviderEntry{}, err
	}
	v2, err := providerScalarField(row, "api", "")
	if err != nil {
		return CustomProviderEntry{}, err
	}
	v3, err := providerScalarField(row, "api_key", "apiKey")
	if err != nil {
		return CustomProviderEntry{}, err
	}
	entry := CustomProviderEntry{BaseURL: v, API: v2, APIKey: v3}
	if row.Lookup("auth_header") != nil && row.Lookup("authHeader") != nil {
		return CustomProviderEntry{}, DbError{Message: "duplicate auth header"}
	}
	flag, ok := row.Get("auth_header")
	if !ok {
		v4, ok2 := row.Get("authHeader")
		if !ok2 {
			v4 = jsonx.Bool(false)
		}
		flag = v4
	}
	found := flag.AsBool()
	if found == nil {
		return CustomProviderEntry{}, DbError{Message: "invalid auth header"}
	}
	entry.AuthHeader = *found
	headers, ok3 := row.Get("headers")
	if !ok3 {
		headers = rulesObj(rt.Map[string, jsonx.Value]{})
	}
	if !headers.IsObject() {
		return CustomProviderEntry{}, DbError{Message: "invalid headers"}
	}
	for _, key := range ompKeys(headers) {
		v5, err := providerScalarField(headers, key, "")
		if err != nil {
			return CustomProviderEntry{}, err
		}
		entry.Headers.Insert(key, v5)
	}
	models, ok4 := row.Get("models")
	if !ok4 {
		models = tourRows([]jsonx.Value{})
	}
	if !models.IsList() {
		return CustomProviderEntry{}, DbError{Message: "invalid models"}
	}
	items := models.Items()
	for i := range len(items) {
		var model jsonx.Value = items[i]
		if !model.IsObject() {
			return CustomProviderEntry{}, DbError{Message: "invalid model"}
		}
		v5, err := providerScalarField(model, "id", "")
		if err != nil {
			return CustomProviderEntry{}, err
		}
		v6, err := providerScalarField(model, "name", "")
		if err != nil {
			return CustomProviderEntry{}, err
		}
		entry.Models = append(entry.Models, CustomModelDef{ID: v5, Name: v6})
	}
	return entry, nil
}

func providerParseModels(text string) (rt.Map[string, CustomProviderEntry], error) {
	doc, err := providerYaml(text)
	if err != nil {
		return rt.Map[string, CustomProviderEntry]{}, err
	}
	var result rt.Map[string, CustomProviderEntry]
	entries, ok := doc.Get("providers")
	if !ok {
		return result, nil
	}
	if !entries.IsObject() {
		return rt.Map[string, CustomProviderEntry]{}, DbError{Message: "invalid providers"}
	}
	for _, id := range ompKeys(entries) {
		v, _ := entries.Get(id)
		v2, err := providerEntry(v)
		if err != nil {
			return rt.Map[string, CustomProviderEntry]{}, err
		}
		result.Insert(id, v2)
	}
	return result, nil
}

func providerApplyCustom(h *Host, row *ProviderSummary, entry CustomProviderEntry) {
	base, api, model := providerCustomDefaults(entry)
	row.BaseURL = base
	row.APIDialect = api
	row.DefaultModel = model
	row.Models = []string{}
	row.Custom = new(true)
	for _, item := range entry.Models {
		row.Models = append(row.Models, item.ID)
	}
	if providerEnvName(entry.APIKey) && !slices.Contains(row.EnvVars, entry.APIKey) {
		row.EnvVars = append(row.EnvVars, entry.APIKey)
	}
	// Discovery never starts a shell to resolve a command-backed key.
	spec := rt.Trim(entry.APIKey)
	if spec == "" || strings.HasPrefix(spec, "!") {
		return
	}
	if providerEnvName(spec) && rt.Trim(rt.Or(h.Env.Var(spec), "")) == "" {
		return
	}
	row.Accounts = append(row.Accounts, ProviderAccount{Source: "models.yml", CredentialType: "api_key", Identity: "models.yml:" + row.ID, Active: true})
}
