package dmb

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type PvCredential struct {
	Token string
	Oauth bool
}

type PvEndpoint struct {
	ID         string
	Model      string
	Kind       string
	Base       string
	Credential PvCredential
	Headers    rt.Map[string, string]
	AuthHeader bool
}

func pvModel(spec string, custom rt.Map[string, CustomProviderEntry], rows []ProviderSummary) (string, string) {
	model := rt.Trim(spec)
	parts := rt.SplitN(model, "/", 2)
	if len(parts) == 2 && (providerKnown(parts[0]) || custom.Has(parts[0])) {
		return parts[0], parts[1]
	}
	for _, id := range slices.Clone(custom.Keys()) {
		entry, ok := custom.GetClone(id)
		if !ok {
			continue
		}
		for _, item := range entry.Models {
			if item.ID == model {
				return id, model
			}
		}
	}
	for _, row := range rows {
		if !row.Connected {
			continue
		}
		if !(model == "") {
			return row.ID, model
		}
		if !(row.DefaultModel == "") {
			return row.ID, row.DefaultModel
		}
	}
	return "openai", model
}

func pvValidModel(model string) bool {
	if strings.Contains(model, "..") {
		return false
	}
	for _, segment := range rt.Split(model, "/") {
		if segment == "" || segment == "." {
			return false
		}
	}
	for c := range rt.Chars(model) {
		if c <= 32 || c == 127 || rt.IsSpace(c) || c == 63 || c == 35 || c == 92 || c == 37 || c == 34 {
			return false
		}
	}
	return !(model == "")
}

func pvDialect(id, api string) string {
	if api == "anthropic-messages" || id == "anthropic" {
		return "anthropic"
	}
	if api == "google-generative-ai" || id == "google" || strings.Contains(id, "gemini") {
		return "gemini"
	}
	if api == "openai-responses" || api == "openai-codex-responses" {
		return "responses"
	}
	return "chat"
}

func pvAgentAccounts(h *Host, cfg StudioConfig, id string, now int64, accounts *[]PvAccount) {
	if cfg.OmpAgentDir != nil {
		path := nativeJoin(*cfg.OmpAgentDir, "agent.db")
		if fileExists(h, path) {
			if result := rt.Try(openDB(path, true)); result.Err == nil {
				func() {
					defer func() {
						SqliteClose(result.Value)
					}()
					v, _ := pvStored(result.Value, id, false, now)
					for _, row := range v {
						*accounts = append(*accounts, row)
					}
				}()
			}
		}
	}
}

func pvEnvAccounts(h *Host, rows []ProviderSummary, id string, accounts *[]PvAccount) {
	for _, row := range rows {
		if row.ID != id {
			continue
		}
		for _, key := range row.EnvVars {
			value := rt.Trim(rt.Or(h.Env.Var(key), ""))
			if !(value == "") {
				*accounts = append(*accounts, PvAccount{Credential: PvCredential{Token: value}})
			}
		}
	}
}

func pvCredential(h *Host, db int, cfg StudioConfig, id string, custom rt.Map[string, CustomProviderEntry], rows []ProviderSummary) (PvCredential, error) {
	// A custom endpoint only gets credentials configured for that endpoint.
	// Never forward a built-in account when an endpoint shadows its name.
	v, v2 := custom.GetClone(id)
	if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
		spec := rt.Trim(result.Value.APIKey)
		if strings.HasPrefix(spec, "!") {
			return PvCredential{}, DbError{Message: "provider key commands are disabled"}
		}
		var key string
		if providerEnvName(spec) {
			key = rt.Or(h.Env.Var(spec), "")
		} else {
			key = spec
		}
		if !(rt.Trim(key) == "") {
			return PvCredential{Token: rt.Trim(key)}, nil
		}
	} else {
		now := h.Clock.Wall().Ns / 1000000
		accounts, _ := pvStored(db, id, true, now)
		pvAgentAccounts(h, cfg, id, now, &accounts)
		pvEnvAccounts(h, rows, id, &accounts)
		if found := pvPick(h, db, id, accounts); found != nil {
			return *found, nil
		}
	}
	return PvCredential{}, DbError{Message: "no active credentials available for provider \"" + id + "\""}
}

func pvEndpoint(h *Host, db int, cfg StudioConfig, spec string) (PvEndpoint, error) {
	custom := providerCustom(h, cfg)
	rows, err := listProviders(h, cfg, true)
	if err != nil {
		return PvEndpoint{}, err
	}
	id, requested := pvModel(spec, custom, rows)
	v, err := providerCatalog(h)
	if err != nil {
		return PvEndpoint{}, err
	}
	base, api, fallback := providerDefaults(v, custom, id)
	var model string
	if requested == "" {
		model = fallback
	} else {
		model = requested
	}
	if !pvValidModel(model) {
		return PvEndpoint{}, DbError{Message: "invalid model_id \"" + model + "\""}
	}
	credential, err := pvCredential(h, db, cfg, id, custom, rows)
	if err != nil {
		return PvEndpoint{}, err
	}
	if base == "" {
		return PvEndpoint{}, DbError{Message: "provider \"" + id + "\" has no base URL configured"}
	}
	entry, ok := custom.GetClone(id)
	if !ok {
		entry = CustomProviderEntry{}
	}
	return PvEndpoint{
		Kind:       pvDialect(id, api),
		ID:         id,
		Model:      model,
		Base:       base,
		Credential: credential,
		Headers:    entry.Headers,
		AuthHeader: entry.AuthHeader,
	}, nil
}

func pvRoute(ep PvEndpoint) string {
	switch ep.Kind {
	case "anthropic":
		return "/v1/messages"
	case "gemini":
		return "/models/" + ep.Model + ":generateContent"
	case "responses":
		return "/responses"
	default:
		return "/chat/completions"
	}
}

func pvHeader(config *string, key, value string) error {
	if !(findRule(compileRule("^[A-Za-z0-9_-]+$"), key, 0) != nil) {
		return DbError{Message: "invalid provider header"}
	}
	for c := range rt.Chars(value) {
		if c < 32 || c == 127 {
			return DbError{Message: "invalid provider header value"}
		}
	}
	*config += ("header = " + jsonx.Encode(key+": "+value) + "\n")
	return nil
}

func pvResponse(bytesValue []byte, ep PvEndpoint, token string) (jsonx.Value, error) {
	raw, err := rt.Text(bytesValue)
	if err != nil {
		return jsonx.Value{}, DbError{Message: "invalid provider response"}
	}
	end, ok := rt.FindLast(raw, "\n")
	if !ok {
		return jsonx.Value{}, DbError{Message: "missing provider status"}
	}
	code, err := rt.ParseUint(raw[end+1:len(raw)], uint16(math.MaxUint16))
	if err != nil {
		return jsonx.Value{}, DbError{Message: "invalid provider status"}
	}
	if code < 200 || code >= 300 {
		var label string
		if ep.Kind == "anthropic" {
			label = "anthropic"
		} else {
			label = ep.ID + " " + ep.Kind
		}
		detail := rt.Trim(raw[:end])
		if !(token == "") {
			detail = rt.Replace(detail, token, "[redacted]")
		}
		for _, key := range slices.Clone(ep.Headers.Keys()) {
			value, ok2 := ep.Headers.Get(key)
			if !ok2 {
				continue
			}
			name := rt.AsciiLower(key)
			if (len(value) >= 16 || strings.Contains(name, "auth") || strings.Contains(name, "key") || strings.Contains(name, "token") || strings.Contains(name, "secret") || strings.Contains(name, "cookie")) && !(value == "") {
				detail = rt.Replace(detail, value, "[redacted]")
			}
		}
		return jsonx.Value{}, DbError{Message: label + " " + strconv.Itoa(int(code)) + ": " + firstChars(detail, 1024)}
	}
	v, err := jsonx.Parse(raw[:end])
	if err != nil {
		return jsonx.Value{}, DbError{Message: "invalid provider JSON"}
	}
	return v, nil
}

func pvPost(h *Host, ep PvEndpoint, doc jsonx.Value, timeoutMs int) (jsonx.Value, error) {
	base := ep.Base
	local, err := pvCheckBase(base)
	if err != nil {
		return jsonx.Value{}, err
	}
	url := base + pvRoute(ep)
	config := "url = " + jsonx.Encode(url) + "\n"
	token := ep.Credential.Token
	if ep.Kind == "anthropic" {
		if err := pvHeader(&config, "anthropic-version", "2023-06-01"); err != nil {
			return jsonx.Value{}, err
		}
		if ep.Credential.Oauth {
			if err := pvHeader(&config, "Authorization", "Bearer "+token); err != nil {
				return jsonx.Value{}, err
			}
			if err := pvHeader(&config, "anthropic-beta", "oauth-2025-04-20"); err != nil {
				return jsonx.Value{}, err
			}
		} else if err := pvHeader(&config, "x-api-key", token); err != nil {
			return jsonx.Value{}, err
		}
	} else {
		if ep.Kind == "gemini" && !ep.AuthHeader {
			if err := pvHeader(&config, "x-goog-api-key", token); err != nil {
				return jsonx.Value{}, err
			}
		} else if err := pvHeader(&config, "Authorization", "Bearer "+token); err != nil {
			return jsonx.Value{}, err
		}
		for _, key := range slices.Clone(ep.Headers.Keys()) {
			if ciIn([]string{"host", "content-length", "transfer-encoding", "connection"}, rt.AsciiLower(key)) {
				return jsonx.Value{}, DbError{Message: "invalid custom provider header"}
			}
			v, ok := ep.Headers.Get(key)
			if !ok {
				continue
			}
			if err := pvHeader(&config, key, v); err != nil {
				return jsonx.Value{}, err
			}
		}
	}
	config += ("data-binary = " + jsonx.Encode(doc.Encode()) + "\n")
	curl, err := netCurl(h)
	if err != nil {
		return jsonx.Value{}, DbError{Message: "curl is required for provider requests"}
	}
	var v string
	if local {
		v = "=http"
	} else {
		v = "=https"
	}
	args := []string{"-q", "--silent", "--globoff", "--proto", v, "--max-time", strconv.Itoa((timeoutMs + 999) / 1000), "--max-filesize", "16777216", "--header", "Content-Type: application/json", "--config", "-", "--write-out", "\n%{http_code}"}
	if local {
		args = append(args, "--noproxy")
		args = append(args, "*")
	}
	bytesValue, err := ghbPipe(h, curl, args, config, 16777220, timeoutMs+1000, "provider")
	if err != nil {
		return jsonx.Value{}, DbError{Message: "provider request failed"}
	}
	v2, err := pvResponse(bytesValue, ep, token)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v2, nil
}

func pvCheckBase(base string) (bool, error) {
	local := findRule(compileRule(`^http://(?:127\.0\.0\.1|localhost|\[::1\])(?::[0-9]{1,5})?(?:/[^?#]*)?$`), base, 0) != nil
	if !local && !(findRule(compileRule("^https://[A-Za-z0-9.-]+(?::[0-9]{1,5})?(?:/[^?#]*)?$"), base, 0) != nil) {
		return false, DbError{Message: "provider requires an HTTPS or loopback URL"}
	}
	for c := range rt.Chars(base) {
		if c <= 32 || c == 34 || c == 92 || c == 127 {
			return false, DbError{Message: "invalid provider URL"}
		}
	}
	return local, nil
}

func providerComplete(h *Host, db int, cfg StudioConfig, req CompletionRequest) (CompletionResult, error) {
	ep, err := pvEndpoint(h, db, cfg, req.Model)
	if err != nil {
		return CompletionResult{}, err
	}
	response, err := pvPost(h, ep, pvPayload(ep.Kind, ep.Model, req), 120000)
	if err != nil {
		return CompletionResult{}, err
	}
	return pvResult(ep.Kind, ep.ID, ep.Model, response), nil
}
