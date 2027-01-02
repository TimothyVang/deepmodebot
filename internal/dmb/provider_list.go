package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type ProviderAccount struct {
	Source         string `json:"source,required"`
	CredentialType string `json:"credential_type,required"`
	Identity       string `json:"identity,omitempty"`
	Email          string `json:"email,omitempty"`
	OrgName        string `json:"org_name,omitempty"`
	ExpiresAt      string `json:"expires_at,omitempty"`
	Expired        bool   `json:"expired"`
	Active         bool   `json:"active"`
	BlockedUntil   string `json:"blocked_until,omitempty"`
	DisabledCause  string `json:"disabled_cause,omitempty"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *ProviderAccount) SetDefaults() {
	v.Active = true
}

type ProviderSummary struct {
	ID           string            `json:"id,required"`
	Name         string            `json:"name,required"`
	LoginKind    string            `json:"login_kind,required"`
	Disabled     string            `json:"disabled,omitempty"`
	LoginWarning string            `json:"login_warning,omitempty"`
	BaseURL      string            `json:"base_url,omitempty"`
	APIDialect   string            `json:"api_dialect,omitempty"`
	DefaultModel string            `json:"default_model,omitempty"`
	Models       []string          `json:"models,omitempty"`
	Connected    bool              `json:"connected"`
	Accounts     []ProviderAccount `json:"accounts,omitempty"`
	Custom       *bool             `json:"custom,omitempty"`
	EnvVars      []string          `json:"env_vars,omitempty"`
}

func addEnvNames(row *ProviderSummary, names jsonx.Value) {
	if names.IsList() {
		items := names.Items()
		for i := range len(items) {
			name := rt.Or(items[i].AsString(), "")
			if !(name == "") && !slices.Contains(row.EnvVars, name) {
				row.EnvVars = append(row.EnvVars, name)
			}
		}
	}
}

func providerSeedModels(row *ProviderSummary, models jsonx.Value) {
	if models.IsList() {
		items := models.Items()
		for i := range len(items) {
			id := streamString(items[i], []string{"id"})
			if i == 0 {
				row.APIDialect = streamString(items[i], []string{"api"})
				url := streamString(items[i], []string{"baseUrl"})
				end := len(url)
				for end > 0 && url[end-1] == 47 {
					end--
				}
				row.BaseURL = url[:end]
				if row.DefaultModel == "" {
					row.DefaultModel = id
				}
			}
			row.Models = append(row.Models, id)
		}
	}
}

func providerSummary(rule, data jsonx.Value) ProviderSummary {
	v, _ := rule.Get("login")
	kind := streamString(v, []string{"kind"})
	v3 := streamString(rule, []string{"id"})
	v4 := streamString(rule, []string{"name"})
	var v2 string
	if kind == "" {
		v2 = "none"
	} else {
		v2 = kind
	}
	row := ProviderSummary{
		ID:           v3,
		Name:         v4,
		LoginKind:    v2,
		Disabled:     streamString(rule, []string{"disabled"}),
		LoginWarning: streamString(rule, []string{"loginWarning"}),
		DefaultModel: streamString(data, []string{"defaultModel"}),
	}
	env, _ := rule.Get("env")
	v5, _ := env.Get("vars")
	addEnvNames(&row, v5)
	v6, _ := data.Get("envVars")
	addEnvNames(&row, v6)
	seed, _ := data.Get("seed")
	models, _ := seed.Get("models")
	providerSeedModels(&row, models)
	switch row.ID {
	case "anthropic":
		if row.BaseURL == "" {
			row.BaseURL = "https://api.anthropic.com"
		}
		row.APIDialect = "anthropic-messages"
	case "openai":
		if row.BaseURL == "" {
			row.BaseURL = "https://api.openai.com/v1"
		}
		if row.APIDialect == "" {
			row.APIDialect = "openai-responses"
		}
	case "openai-codex":
		if row.BaseURL == "" {
			row.BaseURL = "https://chatgpt.com/backend-api/codex"
		}
		row.APIDialect = "openai-codex-responses"
	case "openrouter":
		if row.BaseURL == "" {
			row.BaseURL = "https://openrouter.ai/api/v1"
		}
		if row.APIDialect == "" {
			row.APIDialect = "openai-completions"
		}
	case "google":
		if row.BaseURL == "" {
			row.BaseURL = "https://generativelanguage.googleapis.com/v1beta"
		}
		if row.APIDialect == "" {
			row.APIDialect = "google-generative-ai"
		}
	default:
	}
	return row
}

func studioExecutable(h *Host) (string, error) {
	found := h.Env.Program()
	if found == nil {
		return "", DbError{Message: "missing executable path"}
	}
	bytesValue := *found
	exe := rt.Lossy(bytesValue)
	var executable string
	if strings.Contains(exe, "/") || strings.Contains(exe, "\\") {
		executable = exe
	} else {
		found2 := sys.Which(h.Env, h.Fs, exe, sys.BinaryOnly)
		if found2 == nil {
			return "", DbError{Message: "cannot locate Studio executable on PATH"}
		}
		executable = *found2
	}
	v, err := h.Fs.Resolve(executable)
	if err != nil {
		return "", DbError{Message: "cannot resolve Studio executable"}
	}
	return v, nil
}

func studioAsset(h *Host, name string) (string, error) {
	v, err := packageAsset(h, "native/data/"+name)
	if err != nil {
		return "", DbError{Message: "cannot locate Studio asset " + name}
	}
	return v, nil
}

func providerCatalog(h *Host) (jsonx.Value, error) {
	raw, err := studioAsset(h, "catalog.json")
	if err != nil {
		return jsonx.Value{}, err
	}
	v, err := jsonx.Parse(raw)
	if err != nil {
		return jsonx.Value{}, DbError{Message: "invalid provider catalog"}
	}
	return v, nil
}

// Only project display fields out of SQLite. Private authentication values
// stay in the database and cannot enter the command's JSON serializer.
func accountMetadata(h *Host, path string, local bool, accounts *rt.Map[string, []ProviderAccount]) error {
	v, _ := h.Fs.Exists(path)
	if !v {
		return nil
	}
	db, err := openDB(path, true)
	if err != nil {
		return err
	}
	defer func() {
		SqliteClose(db)
	}()
	var table string
	if local {
		table = "local_credentials"
	} else {
		table = "auth_credentials"
	}
	var data string
	if local {
		data = "c.data_json"
	} else {
		data = "c.data"
	}
	var block string
	matched := false
	if !local {
		v2, err := hasBlockTable(db)
		if err != nil {
			return err
		}
		if v2 {
			matched = true
			block = "(SELECT max(blocked_until_ms) FROM auth_credential_blocks WHERE credential_id=c.id)"
		}
	}
	if !matched {
		block = "0"
	}
	sql := "WITH meta AS (SELECT provider,credential_type,identity_key,disabled_cause,json_extract(" + data + ",'$.email') email,json_extract(" + data + ",'$.organizationName') org,coalesce(json_extract(" + data + ",'$.expires'),0) exp,coalesce(" + block + ",0) until_ms,CAST((julianday('now')-2440587.5)*86400000 AS INTEGER) now_ms FROM " + table + " c WHERE json_valid(" + data + ") ORDER BY c.id) SELECT provider,credential_type,identity_key,disabled_cause,email,org,CASE WHEN exp>0 THEN strftime('%Y-%m-%dT%H:%M:%SZ',exp/1000,'unixepoch') END,exp>0 AND exp<now_ms,CASE WHEN until_ms>now_ms THEN strftime('%Y-%m-%dT%H:%M:%SZ',until_ms/1000,'unixepoch') END FROM meta"
	stmt, err := prepare(db, sql)
	if err != nil {
		return err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	for {
		v3, err := nextRow(db, stmt)
		if err != nil {
			return err
		}
		if !v3 {
			break
		}
		id := columnText(stmt, 0)
		kind := columnText(stmt, 1)
		disabled := columnText(stmt, 3)
		blocked := columnText(stmt, 8)
		list, _ := accounts.GetClone(id)
		var v4 string
		if local {
			v4 = "local"
		} else {
			v4 = "omp"
		}
		list = append(list, ProviderAccount{
			Source:         v4,
			CredentialType: kind,
			Identity:       columnText(stmt, 2),
			DisabledCause:  disabled,
			Email:          columnText(stmt, 4),
			OrgName:        columnText(stmt, 5),
			ExpiresAt:      columnText(stmt, 6),
			Expired:        kind == "oauth" && SqliteNumber(stmt, 7) != 0,
			Active:         disabled == "" && blocked == "",
			BlockedUntil:   blocked,
		})
		accounts.Insert(id, list)
	}
	return nil
}

func listProviders(h *Host, cfg StudioConfig, connected bool) ([]ProviderSummary, error) {
	catalog, err := providerCatalog(h)
	if err != nil {
		return nil, err
	}
	auth, _ := catalog.Get("auth")
	rules, _ := auth.Get("providers")
	data, _ := catalog.Get("providers")
	var accounts rt.Map[string, []ProviderAccount]
	_ = accountMetadata(h, cfg.DBPath, true, &accounts)
	omp := rt.Or(cfg.OmpAgentDir, "")
	if !(omp == "") {
		_ = accountMetadata(h, nativeJoin(omp, "agent.db"), false, &accounts)
	}
	custom := providerCustom(h, cfg)
	var providers rt.Map[string, ProviderSummary]
	providers = providersFromRules(rules, data, providers)
	for _, id := range slices.Clone(custom.Keys()) {
		if providers.Has(id) {
			continue
		}
		row := ProviderSummary{ID: id, Name: id + " (omp models.yml)", LoginKind: "api-key"}
		v, _ := data.Get(id)
		v2, _ := v.Get("envVars")
		addEnvNames(&row, v2)
		providers.Insert(id, row)

	}
	ids := slices.Clone(providers.Keys())
	rt.Sort(ids)
	var out []ProviderSummary
	for _, id2 := range ids {
		row, ok4 := providers.GetClone(id2)
		if !ok4 {
			continue
		}
		v, _ := accounts.GetClone(id2)
		row.Accounts = v
		v2, v3 := custom.GetClone(id2)
		if result := rt.TryOK(v2, v3, rt.NotFound{}); result.Err == nil {
			providerApplyCustom(h, &row, result.Value)
		}
		for _, key := range row.EnvVars {
			if rt.Trim(rt.Or(h.Env.Var(key), "")) == "" {
				continue
			}
			row.Accounts = append(row.Accounts, ProviderAccount{Source: "env", CredentialType: "api_key", Identity: "env:" + key, Active: true})
			break

		}
		for _, account := range row.Accounts {
			if !account.Active {
				continue
			}
			row.Connected = true
			break

		}
		if !connected || row.Connected {
			out = append(out, row)
		}
	}
	return out, nil
}

func providersFromRules(rules, data jsonx.Value, providers rt.Map[string, ProviderSummary]) rt.Map[string, ProviderSummary] {
	if rules.IsList() {
		items := rules.Items()
		for i := range len(items) {
			id := streamString(items[i], []string{"id"})
			v2 := items[i]
			v, _ := data.Get(id)
			row := providerSummary(v2, v)
			providers.Insert(id, row)
		}
	}
	return providers
}

func providersCLI(h *Host, args []string) (byte, error) {
	sub, ok := rt.At(args, 0)
	if !ok {
		sub = "list"
	}
	if !strings.HasPrefix(sub, "-") && sub != "list" {
		v, err := providerLoginCLI(h, args)
		if err != nil {
			return 0, err
		}
		return v, nil
	}
	rows, err := listProviders(h, studioConfig(h, ""), slices.Contains(args, "--connected") || slices.Contains(args, "-connected"))
	if err != nil {
		failure := err.(DbError)
		h.Stdio.Eprintln("dmb-studio providers: " + failure.Message)
		return 1, nil
	}
	if slices.Contains(args, "--json") || slices.Contains(args, "-json") {
		if err := h.Stdio.Write([]byte(prettyJSON(jsonx.Encode(rows)) + "\n")); err != nil {
			return 0, err
		}
	} else {
		for _, row := range rows {
			var mark string
			if row.Connected {
				mark = "*"
			} else {
				mark = " "
			}
			if err := h.Stdio.Write([]byte("[" + mark + "] " + padField(row.ID, 24) + " " + padField(row.LoginKind, 12) + " " + row.Name + "\n")); err != nil {
				return 0, err
			}
		}
	}
	return 0, nil
}
