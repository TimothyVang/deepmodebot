package dmb

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// Login rules and endpoint templates are read only from the packaged provider catalog.
func oauthResolve(h *Host, value jsonx.Value) string {
	for _, name := range visualStrings(value, "env") {
		text := rt.Trim(rt.Or(h.Env.Var(name), ""))
		if !(text == "") {
			return text
		}
	}
	raw := boardDisplay(value, "value", "")
	if boardDisplay(value, "encoding", "") == "base64" && !(raw == "") {
		if result := rt.Try(rt.Base64Decode([]byte(raw), rt.Base64Standard)); result.Err == nil {
			if result2 := rt.Try(rt.Text(result.Value)); result2.Err == nil {
				return result2.Value
			}
		}
	}
	return raw
}

func pvFormEncode(value string) string {
	digits := "0123456789ABCDEF"
	encoded := []byte(nil)
	for _, b := range []byte(value) {
		if rt.IsASCIIAlnum(b) || b == 42 || b == 45 || b == 46 || b == 95 {
			encoded = append(encoded, b)
		} else if b == 32 {
			encoded = append(encoded, 43)
		} else {
			encoded = append(encoded, 37)
			encoded = append(encoded, digits[int(b)/16])
			encoded = append(encoded, digits[int(b)%16])
		}
	}
	return rt.Lossy(encoded)
}

func oauthPersist(h *Host, db int, id, kind string, cred jsonx.Value) error {
	identity := boardDisplay(cred, "email", "")
	if identity == "" {
		identity = boardDisplay(cred, "accountId", "")
	}
	stamp := traceIso(h.Clock.Wall())
	sql := "INSERT INTO local_credentials(provider,credential_type,data_json,identity_key,disabled_cause,created_at,updated_at) VALUES (?1,?2,?3,?4,'',?5,?5)"
	if err := executeBound(db, sql, []Param{ParamText{id}, ParamText{kind}, ParamText{orderedJSON(cred)}, ParamText{identity}, ParamText{stamp}}); err != nil {
		return err
	}
	return nil
}

func oauthApikey(h *Host, server *StudioMcp, provider, key string) (jsonx.Value, error) {
	if rt.Trim(key) == "" {
		return jsonx.Value{}, DbError{Message: "api_key is required"}
	}
	data := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "type", B: cockpitStr("api_key")}, rt.Tuple2[string, jsonx.Value]{A: "key", B: cockpitStr(rt.Trim(key))}})
	if err := oauthPersist(h, server.DB, provider, "api_key", data); err != nil {
		return jsonx.Value{}, err
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "ok", B: jsonx.Bool(true)}, rt.Tuple2[string, jsonx.Value]{A: "provider", B: cockpitStr(provider)}}), nil
}

func oauthBody(params rt.Map[string, string], json bool) string {
	keys := slices.Clone(params.Keys())
	rt.Sort(keys)
	var pairs []string
	for _, key := range keys {
		value, ok := params.Get(key)
		if !ok {
			continue
		}
		if json {
			pairs = append(pairs, jsonx.Encode(key)+":"+jsonx.Encode(value))
		} else if !(value == "") {
			pairs = append(pairs, pvFormEncode(key)+"="+pvFormEncode(value))
		}
	}
	if json {
		return "{" + strings.Join(pairs, ",") + "}"
	}
	return strings.Join(pairs, "&")
}

func oauthURLConfig(url string) (string, error) {
	if !(findRule(compileRule("^https://[A-Za-z0-9.-]+(?::[0-9]{1,5})?(?:/[^#]*)?$"), url, 0) != nil) {
		return "", DbError{Message: "invalid OAuth HTTPS endpoint"}
	}
	for c := range rt.Chars(url) {
		if c <= 32 || c == 34 || c == 92 || c == 127 {
			return "", DbError{Message: "invalid OAuth endpoint"}
		}
	}
	return "url = " + jsonx.Encode(url) + "\n", nil
}

func oauthPostConfig(h *Host, spec jsonx.Value, params, vars rt.Map[string, string]) (string, error) {
	v, _ := spec.Get("url")
	url := pvTemplate(oauthResolve(h, v), vars)
	config, err := oauthURLConfig(url)
	if err != nil {
		return "", err
	}
	json := boardDisplay(spec, "body", "") == "json"
	if err := pvHeader(&config, "Accept", "application/json"); err != nil {
		return "", err
	}
	var v2 string
	if json {
		v2 = "application/json"
	} else {
		v2 = "application/x-www-form-urlencoded"
	}
	if err := pvHeader(&config, "Content-Type", v2); err != nil {
		return "", err
	}
	headers, _ := spec.Get("headers")
	for _, key := range slices.Clone(decisionFields(headers).Keys()) {
		if ciIn([]string{"host", "content-length", "transfer-encoding", "connection"}, rt.AsciiLower(key)) {
			return "", DbError{Message: "invalid OAuth header"}
		}
		if err := pvHeader(&config, key, pvTemplate(boardDisplay(headers, key, ""), vars)); err != nil {
			return "", err
		}
	}
	config += ("data-binary = " + jsonx.Encode(oauthBody(params, json)) + "\n")
	return config, nil
}

func oauthTokenReply(raw string) (jsonx.Value, error) {
	end, ok := rt.FindLast(raw, "\n")
	if !ok {
		return jsonx.Value{}, DbError{Message: "missing OAuth response status"}
	}
	status, err := rt.ParseUint(raw[end+1:], uint16(math.MaxUint16))
	if err != nil {
		return jsonx.Value{}, DbError{Message: "invalid OAuth response status"}
	}
	body, err := jsonx.Parse(raw[:end])
	if err != nil {
		body = jsonx.Value{}
	}
	if status < 200 || status >= 300 {
		// Device polling depends on these two signals. Never echo provider bodies or tokens.
		code := boardDisplay(body, "error", "")
		if code == "slow_down" || code == "authorization_pending" {
			return jsonx.Value{}, DbError{Message: "token endpoint returned " + strconv.Itoa(int(status)) + ": " + code}
		}
		return jsonx.Value{}, DbError{Message: "token endpoint returned " + strconv.Itoa(int(status))}
	}
	if !body.IsObject() {
		return jsonx.Value{}, DbError{Message: "invalid OAuth response"}
	}
	return body, nil
}

func oauthSend(h *Host, config string) (jsonx.Value, error) {
	curl, err := netCurl(h)
	if err != nil {
		return jsonx.Value{}, DbError{Message: "curl is required for OAuth"}
	}
	args := []string{"-q", "--silent", "--globoff", "--proto", "=https", "--max-time", "30", "--max-filesize", "4194304", "--config", "-", "--write-out", "\n%{http_code}"}
	bytesValue, err := ghbPipe(h, curl, args, config, 4194308, 35000, "OAuth")
	if err != nil {
		return jsonx.Value{}, DbError{Message: "OAuth request failed"}
	}
	v, err := rt.Text(bytesValue)
	if err != nil {
		return jsonx.Value{}, DbError{Message: "invalid OAuth response"}
	}
	v2, err := oauthTokenReply(v)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v2, nil
}

func oauthPost(h *Host, spec jsonx.Value, params, vars rt.Map[string, string]) (jsonx.Value, error) {
	v, err := oauthPostConfig(h, spec, params, vars)
	if err != nil {
		return jsonx.Value{}, err
	}
	v2, err := oauthSend(h, v)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v2, nil
}

func oauthUserinfo(h *Host, info jsonx.Value, access string) string {
	url := boardDisplay(info, "url", "")
	if url == "" || access == "" {
		return ""
	}
	config, err := oauthURLConfig(url)
	if err != nil {
		return ""
	}
	if err := pvHeader(&config, "Authorization", "Bearer "+access); err != nil {
		return ""
	}
	reply, err := oauthSend(h, config)
	if err != nil {
		return ""
	}
	path := boardDisplay(info, "email", "")
	var v string
	if path == "" {
		v = "email"
	} else {
		v = path
	}
	return pvStringPath(reply, v)
}

func oauthVars(h *Host, login jsonx.Value) rt.Map[string, string] {
	var vars rt.Map[string, string]
	v, _ := login.Get("clientId")
	vars.Insert("client_id", oauthResolve(h, v))
	v2, _ := login.Get("clientSecret")
	vars.Insert("client_secret", oauthResolve(h, v2))
	v3, _ := login.Get("baseUrl")
	vars.Insert("base", gapTrimEnd(oauthResolve(h, v3), "/"))
	return vars
}

func oauthGrant(spec jsonx.Value, vars rt.Map[string, string], refresh bool, organization string, pkce bool) rt.Map[string, string] {
	var params rt.Map[string, string]
	client, _ := vars.Get("client_id")
	secret, _ := vars.Get("client_secret")
	if !refresh || !(client == "") {
		params.Insert("client_id", client)
	}
	if !(secret == "") {
		params.Insert("client_secret", secret)
	}
	if refresh {
		params.Insert("grant_type", "refresh_token")
		v, _ := vars.Get("refresh_token")
		params.Insert("refresh_token", v)
		if !(organization == "") {
			params.Insert("organization_id", organization)
		}
	} else {
		params.Insert("grant_type", "authorization_code")
		v, _ := vars.Get("code")
		params.Insert("code", v)
		v2, _ := vars.Get("redirect_uri")
		params.Insert("redirect_uri", v2)
		if pkce {
			v3, _ := vars.Get("code_verifier")
			params.Insert("code_verifier", v3)
		}
	}
	extra, _ := spec.Get("params")
	for _, key := range slices.Clone(decisionFields(extra).Keys()) {
		params.Insert(key, pvTemplate(boardDisplay(extra, key, ""), vars))
	}
	return params
}

type OAuthGrant struct {
	State    string
	Verifier string
	Redirect string
	Code     string
}

func oauthExchange(h *Host, db int, rule jsonx.Value, grant OAuthGrant) error {
	login, ok := rule.Get("login")
	if !ok {
		return DbError{Message: "missing login rule"}
	}
	spec, _ := login.Get("token")
	v, _ := spec.Get("url")
	if !v.IsObject() {
		return DbError{Message: "missing token endpoint in provider rule"}
	}
	vars := oauthVars(h, login)
	vars.Insert("state", grant.State)
	vars.Insert("redirect_uri", grant.Redirect)
	vars.Insert("code", grant.Code)
	vars.Insert("code_verifier", grant.Verifier)
	params := oauthGrant(spec, vars, false, "", mcpBool(login, "pkce"))
	body, err := oauthPost(h, spec, params, vars)
	if err != nil {
		return err
	}
	v2, _ := login.Get("credential")
	cred := pvMapCredential(v2, body, jsonx.Value{}, h.Clock.Wall().Ns/1000000)
	if boardDisplay(cred, "access", "") == "" {
		return DbError{Message: "missing OAuth access token"}
	}
	if boardDisplay(cred, "email", "") == "" {
		v3, _ := login.Get("userinfo")
		email := oauthUserinfo(h, v3, boardDisplay(cred, "access", ""))
		if !(email == "") {
			cred = tourPut(cred, "email", cockpitStr(email))
		}
	}
	id := boardDisplay(rule, "storeCredentialsAs", "")
	if id == "" {
		id = boardDisplay(rule, "id", "")
	}
	if err := oauthPersist(h, db, id, "oauth", cred); err != nil {
		return err
	}
	return nil
}

func oauthRefresh(h *Host, rule, prev jsonx.Value) (jsonx.Value, error) {
	id := boardDisplay(rule, "id", "")
	refresh, _ := rule.Get("refresh")
	spec, _ := refresh.Get("token")
	if !spec.IsObject() {
		return jsonx.Value{}, DbError{Message: "provider \"" + id + "\" has no declarative token refresh rule"}
	}
	token := boardDisplay(prev, "refresh", "")
	if token == "" {
		return jsonx.Value{}, DbError{Message: "provider \"" + id + "\" missing refresh_token"}
	}
	v, _ := rule.Get("login")
	vars := oauthVars(h, v)
	vars.Insert("refresh_token", token)
	vars.Insert("refresh_reason", "proactive_expiry")
	vars.Insert("claude_code_sdk_version", "1.0.0")
	params := oauthGrant(spec, vars, true, boardDisplay(prev, "activeOrganizationId", ""), false)
	body, err := oauthPost(h, spec, params, vars)
	if err != nil {
		return jsonx.Value{}, err
	}
	v2, _ := refresh.Get("credential")
	return pvMapCredential(v2, body, prev, h.Clock.Wall().Ns/1000000), nil
}
