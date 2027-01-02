package dmb

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func pvTemplate(tpl string, vars rt.Map[string, string]) string {
	out := tpl
	for _, key := range slices.Clone(vars.Keys()) {
		v, ok := vars.Get(key)
		if !ok {
			continue
		}
		out = rt.Replace(out, "{"+key+"}", v)
	}
	return out
}

func pvJSONPath(obj jsonx.Value, dotted string) *jsonx.Value {
	if dotted == "" {
		return nil
	}
	var current jsonx.Value = obj
	for _, key := range rt.Split(dotted, ".") {
		v, ok := current.Get(key)
		if !ok {
			return nil
		}
		current = v
	}
	return new(current)
}

func pvStringPath(obj jsonx.Value, dotted string) string {
	found := pvJSONPath(obj, dotted)
	if found == nil {
		found = new(jsonx.Value{})
	}
	return rt.Or(found.AsString(), "")
}

func pvF64Path(obj jsonx.Value, dotted string) float64 {
	found := pvJSONPath(obj, dotted)
	if found == nil {
		found = new(jsonx.Value{})
	}
	return rt.Or(found.AsFloat(), 0.0)
}

func pvSelectField(selector, body jsonx.Value, fallback string) string {
	literal := boardDisplay(selector, "literal", "")
	if !(literal == "") {
		return literal
	}
	selected := pvStringPath(body, boardDisplay(selector, "path", ""))
	if !(selected == "") {
		return selected
	}
	return pvStringPath(body, fallback)
}

func pvExpiration(spec, body jsonx.Value, nowMs, previous int64) int64 {
	mapping, _ := spec.Get("expires")
	if boardDisplay(mapping, "mode", "") == "never" {
		return previous
	}
	path := boardDisplay(mapping, "path", "")
	if path == "" {
		path = "expires_in"
	}
	var skew int64
	if mapping.IsObject() {
		v, _ := mapping.Get("skewMs")
		skew = rt.Or(v.AsInt64(), 0)
	} else {
		skew = 60000
	}
	seconds := pvF64Path(body, path)
	if seconds <= 0.0 {
		return previous
	}
	ms := seconds * 1000.0
	var duration int64
	if ms >= float64(int64(math.MaxInt64)) {
		duration = int64(math.MaxInt64)
	} else {
		duration = int64(ms)
	}
	sum := pvTotal(nowMs, duration)
	if skew > 0 && sum < int64(math.MinInt64)+skew {
		return int64(math.MinInt64)
	}
	if skew < 0 && sum > int64(math.MaxInt64)+skew {
		return int64(math.MaxInt64)
	}
	return sum - skew
}

func pvMapCredential(spec jsonx.Value, body, prev jsonx.Value, nowMs int64) jsonx.Value {
	var fields rt.Map[string, jsonx.Value]
	fields.Insert("type", cockpitStr("oauth"))
	for _, key := range []string{"key", "activeOrganizationId", "projectId"} {
		value := boardDisplay(prev, key, "")
		if !(value == "") {
			fields.Insert(key, cockpitStr(value))
		}
	}
	for _, item := range []rt.Tuple3[string, string, string]{rt.Tuple3[string, string, string]{A: "access", B: "access", C: "access_token"}, rt.Tuple3[string, string, string]{A: "refresh", B: "refresh", C: "refresh_token"}, rt.Tuple3[string, string, string]{A: "accountId", B: "accountId", C: ""}, rt.Tuple3[string, string, string]{A: "email", B: "email", C: ""}, rt.Tuple3[string, string, string]{A: "orgId", B: "organizationId", C: ""}, rt.Tuple3[string, string, string]{A: "orgName", B: "organizationName", C: ""}, rt.Tuple3[string, string, string]{A: "enterpriseUrl", B: "enterpriseUrl", C: ""}} {
		v, _ := spec.Get(item.A)
		value := pvSelectField(v, body, item.C)
		if value == "" {
			value = boardDisplay(prev, item.B, "")
		}
		if !(value == "") {
			fields.Insert(item.B, cockpitStr(value))
		}
	}
	v, _ := prev.Get("expires")
	previous := rt.Or(v.AsInt64(), 0)
	expires := pvExpiration(spec, body, nowMs, previous)
	if expires != 0 {
		v2, err := jsonx.Parse(strconv.FormatInt(expires, 10))
		if err != nil {
			v2 = jsonx.Value{}
		}
		fields.Insert("expires", v2)
	}
	return rulesObj(fields)
}

type PvCallback interface{ isPvCallback() }

type PvCallbackCode struct{ Value string }
type PvCallbackError struct{ Value string }
type PvCallbackNotFound struct{}
type PvCallbackBadRequest struct{ Value string }

func (PvCallbackCode) isPvCallback()       {}
func (PvCallbackError) isPvCallback()      {}
func (PvCallbackNotFound) isPvCallback()   {}
func (PvCallbackBadRequest) isPvCallback() {}

func pvQuery(url rt.URL) rt.Map[string, string] {
	var params rt.Map[string, string]
	if url.Query == nil {
		return params
	}
	query := *url.Query
	for _, field := range rt.Split(query, "&") {
		if field == "" {
			continue
		}
		pair := rt.SplitN(field, "=", 2)
		key := percentUnquote(rt.Replace(pair[0], "+", " "))
		v, _ := rt.At(pair, 1)
		val := percentUnquote(rt.Replace(v, "+", " "))
		params.Insert(key, val)
	}
	return params
}

func pvMatchesState(received, expected string) bool {
	return !(received == "") && rt.SameSecret([]byte(received), []byte(expected))
}

func pvManualCode(pasted, expectedState string) (string, error) {
	raw := rt.Trim(pasted)
	code := ""
	state := ""
	if strings.Contains(raw, "://") {
		url, err := rt.ParseURL(raw)
		if err != nil {
			return "", DbError{Message: "invalid pasted redirect URL"}
		}
		params := pvQuery(url)
		v, _ := params.Get("code")
		code = v
		v2, _ := params.Get("state")
		state = v2
	} else {
		pieces := rt.SplitN(raw, "#", 2)
		v, _ := rt.At(pieces, 0)
		code = v
		v2, _ := rt.At(pieces, 1)
		state = v2
	}
	if rt.Trim(code) == "" {
		return "", DbError{Message: "authorization code is required"}
	}
	if !(expectedState == "") && !pvMatchesState(rt.Trim(state), expectedState) {
		return "", DbError{Message: "oauth state missing or mismatched"}
	}
	return rt.Trim(code), nil
}

func pvCallback(request string, expectedPath, expectedState string) PvCallback {
	line, _ := rt.At(rt.SplitN(request, "\n", 2), 0)
	target, ok2 := rt.At(rt.Fields(line), 1)
	if !ok2 {
		return PvCallbackBadRequest{"Bad request"}
	}
	if !strings.HasPrefix(target, "/") || strings.HasPrefix(target, "//") {
		return PvCallbackBadRequest{"Bad request"}
	}
	url, err := rt.ParseURL("http://localhost" + target)
	if err != nil {
		return PvCallbackBadRequest{"Bad request"}
	}
	if url.Host != "localhost" {
		return PvCallbackBadRequest{"Bad request"}
	}
	if url.Path != expectedPath {
		return PvCallbackNotFound{}
	}
	params := pvQuery(url)
	v, _ := params.Get("state")
	if !pvMatchesState(v, expectedState) {
		return PvCallbackBadRequest{"Invalid or mismatched OAuth callback state."}
	}
	v2, v3 := params.Get("error")
	if result := rt.TryOK(v2, v3, rt.NotFound{}); result.Err == nil {
		desc, _ := params.Get("error_description")
		return PvCallbackError{"oauth error: " + result.Value + " " + desc}
	}
	code, _ := params.Get("code")
	if code == "" {
		return PvCallbackBadRequest{"Missing OAuth authorization code."}
	}
	return PvCallbackCode{code}
}
