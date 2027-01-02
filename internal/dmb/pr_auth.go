package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

var prDiscoveryProviders []string = []string{"native", "omp-plugins", "claude", "agent-plugins", "codex", "agents", "claude-plugins", "gemini", "opencode", "cursor", "windsurf", "cline", "github", "vscode", "agents-md", "claude-md", "custom-context", "mcp-json", "ssh-json", "builtin-defaults"}

var prGithubTokenVars []string = []string{"GH_TOKEN", "GITHUB_TOKEN", "GH_ENTERPRISE_TOKEN", "GITHUB_ENTERPRISE_TOKEN"}

func prCredentialPattern() Pattern {
	return compileRule("(?i)(?:KEY|TOKEN|SECRET|PASSWORD|CREDENTIALS|COOKIES|PAT)(?:_ID)?$|^(?:AWS|AZURE|GOOGLE|GCLOUD|VERTEX|BEDROCK|ANTHROPIC|OPENAI|CODEX|GEMINI|CLAUDE_CODE_USE|OMP_AUTH_BROKER|PI_AUTH_BROKER)_")
}

func prSensitiveKey(pattern Pattern, key string, keepGithub bool) bool {
	upper := rt.AsciiUpper(key)
	if keepGithub && slices.Contains(prGithubTokenVars, upper) {
		return false
	}
	return findRule(pattern, upper, 0) != nil
}

func prScrubbedEnv(h *Host, keepGithub bool) rt.Map[string, string] {
	pattern := prCredentialPattern()
	var out rt.Map[string, string]
	for _, pair := range h.Env.Entries() {
		key, err := rt.Text(pair.Key)
		if err != nil {
			continue
		}
		if prSensitiveKey(pattern, key, keepGithub) {
			continue
		}
		value, err := rt.Text(pair.Value)
		if err != nil {
			continue
		}
		out.Insert(key, value)
	}
	return out
}

// Inspect assignment names only. Never include their values in policy diagnostics.
func prEnvNames(text, provider string) []string {
	assignment := compileRule(`^\s*(?:export\s+)?([A-Za-z_][A-Za-z0-9_]*)\s*=`)
	sensitive := prCredentialPattern()
	var names rt.Map[string, bool]
	for _, line := range rt.Split(text, "\n") {
		found := findRule(assignment, line, 0)
		if found == nil {
			continue
		}
		name := found.Groups[1]
		if prSensitiveKey(sensitive, name, !strings.HasPrefix(provider, "github")) {
			names.Insert(name, true)
		}
	}
	sorted := slices.Clone(names.Keys())
	rt.Sort(sorted)
	return sorted
}

func prLoginPolicy(h *Host, dir, provider string, workspaces []string) error {
	for _, name := range []string{"models.yml", "models.yaml", "models.json"} {
		path := nativeJoin(dir, name)
		if fileExists(h, path) {
			return UsageError{Message: "pr-agent: " + path + " can reroute or re-key `" + provider + "`; move it aside to run"}
		}
	}
	folders := []string{dir}
	if result := rt.Try(rt.ParentPathIn(rt.HostFlavor(), dir)); result.Err == nil {
		folders = append(folders, result.Value)
	}
	for _, workspace := range workspaces {
		folders = append(folders, workspace)
	}
	var seen rt.Set[string]
	for _, folder := range folders {
		path := nativeJoin(folder, ".env")
		if seen.Has(path) || !fileExists(h, path) {
			continue
		}
		seen.Insert(path)
		text, err := h.Fs.ReadText(path)
		if err != nil {
			return UsageError{Message: "pr-agent: cannot read .env policy input; check read permissions"}
		}
		names := prEnvNames(text, provider)
		if !(len(names) == 0) {
			return UsageError{Message: "pr-agent: " + path + " sets " + strings.Join(names, ", ") + ", which could bill an API key or reroute the login"}
		}
	}
	return nil
}

// The query intentionally selects only active row metadata. No credential payloads are read.
func prOauthIds(db int, provider string) ([]string, error) {
	stmt, err := prepare(db, "SELECT CASE WHEN typeof(id) IN ('integer','text') THEN id ELSE '' END,\n        provider,credential_type,typeof(provider),typeof(credential_type)\n        FROM auth_credentials WHERE disabled_cause IS NULL")
	if err != nil {
		failure := err.(DbError)
		return nil, UsageError{Message: "pr-agent: cannot query auth_credentials: " + failure.Message}
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	var ids rt.Map[string, bool]
	var kinds rt.Map[string, bool]
	for {
		row, err := nextRow(db, stmt)
		if err != nil {
			failure := err.(DbError)
			return nil, UsageError{Message: "pr-agent: row decode failed: " + failure.Message}
		}
		if !row {
			break
		}
		if columnText(stmt, 3) != "text" || columnText(stmt, 4) != "text" {
			return nil, UsageError{Message: "pr-agent: row decode failed: expected text provider and credential type"}
		}
		if columnText(stmt, 1) != provider {
			continue
		}
		kinds.Insert(columnText(stmt, 2), true)
		ids.Insert(columnText(stmt, 0), true)
	}
	if kinds.Len() != 1 || kinds.Lookup("oauth") == nil || ids.Len() == 0 || ids.Lookup("") != nil {
		labels := slices.Clone(kinds.Keys())
		rt.Sort(labels)
		var quoted []string
		for _, label := range labels {
			quoted = append(quoted, jsonx.Encode(label))
		}
		description := "{" + strings.Join(quoted, ", ") + "}"
		return nil, UsageError{Message: "pr-agent: `" + provider + "` logins are " + description + ", not OAuth only"}
	}
	result := slices.Clone(ids.Keys())
	rt.Sort(result)
	return result, nil
}

func prVerifyOauthStore(h *Host, agentDir, model string, workspaces []string) ([]string, error) {
	slash, ok := rt.Find(model, "/")
	if !ok {
		return nil, UsageError{Message: "pr-agent: name the provider in --model (e.g. anthropic/" + model + "), so the run can be checked against an OAuth login"}
	}
	provider := model[:slash]
	if slices.Contains(prDiscoveryProviders, provider) {
		return nil, UsageError{Message: "pr-agent: `" + provider + "` is also a discovery source and would be disabled; pick another --model"}
	}
	for _, key := range []string{"OMP_AUTH_BROKER_URL", "PI_AUTH_BROKER_URL"} {
		if !(rt.Or(h.Env.Var(key), "") == "") {
			return nil, UsageError{Message: "pr-agent: auth broker URL is set, so logins cannot be checked locally"}
		}
	}
	path := nativeJoin(agentDir, "agent.db")
	if !fileExists(h, path) {
		return nil, UsageError{Message: "pr-agent: cannot find auth store (" + path + ") to confirm an OAuth login"}
	}
	db, err := openDB(path, true)
	if err != nil {
		failure := err.(DbError)
		return nil, UsageError{Message: "pr-agent: cannot open auth store " + path + ": " + failure.Message}
	}
	defer func() {
		SqliteClose(db)
	}()
	if err := execute(db, "PRAGMA trusted_schema=OFF"); err != nil {
		return nil, UsageError{Message: "pr-agent: cannot restrict auth store schema"}
	}
	ids, err := prOauthIds(db, provider)
	if err != nil {
		return nil, err
	}
	if err := prLoginPolicy(h, agentDir, provider, workspaces); err != nil {
		return nil, err
	}
	return ids, nil
}
