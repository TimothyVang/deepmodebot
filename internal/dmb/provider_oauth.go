package dmb

import (
	"encoding/hex"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

// Only the public projection is returned to the CLI and Studio clients.
type PvLogin struct {
	Rule         jsonx.Value
	Public       jsonx.Value
	Start        int
	State        string
	Verifier     string
	Redirect     string
	Path         string
	UserCode     string
	Instructions string
	DeviceCode   string
	NextPoll     int
	Interval     int
	Listener     int32
	Client       int32
	Accepted     int
	Input        string
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *PvLogin) SetDefaults() {
	v.Public = jsonx.Value{}
	v.Path = "/callback"
	v.Interval = 5
	v.Listener = -1
	v.Client = -1
}

type PvLogins struct {
	Sessions rt.Map[string, PvLogin]
}

func oauthRandom(h *Host, size int) (string, error) {
	bytesValue, err := h.Random.Bytes(size)
	if err != nil {
		return "", DbError{Message: "cannot generate OAuth state"}
	}
	return hex.EncodeToString(bytesValue), nil
}

func oauthRule(h *Host, provider string) (jsonx.Value, error) {
	v, err := providerCatalog(h)
	if err != nil {
		return jsonx.Value{}, err
	}
	auth, _ := v.Get("auth")
	for _, rule := range rulesRows(auth, "providers") {
		if boardDisplay(rule, "id", "") == provider {
			return rule, nil
		}
	}
	return jsonx.Value{}, DbError{Message: "unknown provider \"" + provider + "\""}
}

func oauthBind(h *Host, session *PvLogin, port int64) bool {
	sock, err := sys.ParseSocket("127.0.0.1:" + strconv.FormatInt(port, 10))
	if err != nil {
		return false
	}
	fd, err := h.Net.Listen(sock, sys.ListenOptions{})
	if err != nil {
		return false
	}
	if rt.TryUnit(h.Net.SetNonblocking(fd, true)).Err != nil {
		h.Net.CloseQuiet(fd)
		return false
	}
	actual, err := h.Net.LocalPort(fd)
	if err != nil {
		h.Net.CloseQuiet(fd)
		return false
	}
	session.Listener = fd.Number()
	if session.Redirect == "" {
		v, _ := session.Rule.Get("login")
		cb, _ := v.Get("callback")
		var host string
		if boardDisplay(cb, "hostname", "") == "127.0.0.1" {
			host = "127.0.0.1"
		} else {
			host = "localhost"
		}
		session.Redirect = "http://" + host + ":" + strconv.Itoa(int(actual)) + session.Path
	}
	return true
}

func oauthCodeStart(h *Host, session *PvLogin, provider string, login jsonx.Value) (string, error) {
	v, _ := login.Get("clientId")
	client := oauthResolve(h, v)
	v2, _ := login.Get("authorizeUrl")
	base := oauthResolve(h, v2)
	if client == "" || base == "" {
		return "", DbError{Message: "provider \"" + provider + "\" missing clientId or authorizeUrl"}
	}
	if _, err := rt.ParseURL(base); err != nil {
		return "", DbError{Message: "invalid authorizeUrl"}
	}
	v3, err := oauthRandom(h, 16)
	if err != nil {
		return "", err
	}
	session.State = v3
	random, err := h.Random.Bytes(32)
	if err != nil {
		return "", DbError{Message: "cannot generate OAuth verifier"}
	}
	session.Verifier = ghbB64(random)
	cb, _ := login.Get("callback")
	v4, _ := cb.Get("redirectUri")
	session.Redirect = oauthResolve(h, v4)
	path := boardDisplay(cb, "path", "")
	if !(path == "") {
		session.Path = path
	}
	if !mcpBool(cb, "manualOnly") {
		v5, _ := cb.Get("port")
		port := rt.Or(v5.AsInt64(), 0)
		v6, _ := cb.Get("portFallback")
		fallback := rt.Or(v6.AsBool(), true)
		if !oauthBind(h, session, port) && !(fallback && oauthBind(h, session, 0)) && session.Redirect == "" {
			return "", DbError{Message: "bind oauth callback listener on localhost:" + strconv.FormatInt(port, 10)}
		}
	}
	query := []string{"response_type=code", "client_id=" + pvFormEncode(client)}
	if !(session.Redirect == "") {
		query = append(query, "redirect_uri="+pvFormEncode(session.Redirect))
	}
	scopes := cockpitStrings(login, "scopes")
	sep := boardDisplay(login, "scopeSeparator", "")
	if !(len(scopes) == 0) {
		var v7 string
		if sep == "" {
			v7 = " "
		} else {
			v7 = sep
		}
		query = append(query, "scope="+pvFormEncode(strings.Join(scopes, v7)))
	}
	if mcpBool(login, "pkce") {
		hash := rt.SHA256([]byte(session.Verifier))
		query = append(query, "code_challenge="+ghbB64(hash))
		query = append(query, "code_challenge_method=S256")
	}
	query = append(query, "state="+session.State)
	extra, _ := login.Get("authorizeParams")
	keys := slices.Clone(decisionFields(extra).Keys())
	rt.Sort(keys)
	for _, key := range keys {
		query = append(query, pvFormEncode(key)+"="+pvFormEncode(boardDisplay(extra, key, "")))
	}
	var v8 string
	if strings.Contains(base, "?") {
		v8 = "&"
	} else {
		v8 = "?"
	}
	return base + v8 + strings.Join(query, "&"), nil
}

func oauthStart(h *Host, server *StudioMcp, provider string) (jsonx.Value, error) {
	rule, err := oauthRule(h, provider)
	if err != nil {
		return jsonx.Value{}, err
	}
	login, ok := rule.Get("login")
	if !ok {
		return jsonx.Value{}, DbError{Message: "provider \"" + provider + "\" has no login flow configured"}
	}
	kind := boardDisplay(login, "kind", "")
	oauthTick(h, server)
	count := 0
	for _, item := range server.Logins.Sessions.Values() {
		if boardDisplay(item.Public, "status", "") == "pending" {
			count++
		}
	}
	if count >= 32 {
		return jsonx.Value{}, DbError{Message: "too many concurrent pending oauth sessions"}
	}
	id, err := oauthRandom(h, 12)
	if err != nil {
		return jsonx.Value{}, err
	}
	s := PvLogin{
		Rule:         rule,
		Start:        h.Clock.Now(),
		Instructions: boardDisplay(login, "instructions", ""),
		Public:       jsonx.Value{},
		Path:         "/callback",
		Interval:     5,
		Listener:     -1,
		Client:       -1,
	}
	var url string
	switch kind {
	case "oauth-code":
		v, err := oauthCodeStart(h, &s, provider, login)
		if err != nil {
			return jsonx.Value{}, err
		}
		url = v
	case "device-code":
		v2, err := oauthDeviceStart(h, &s)
		if err != nil {
			return jsonx.Value{}, err
		}
		url = v2
	default:
		return jsonx.Value{}, DbError{Message: "provider \"" + provider + "\" uses login kind \"" + kind + "\" (use API key or native CLI login)"}
	}
	obj := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "provider_id", B: cockpitStr(provider)}, rt.Tuple2[string, jsonx.Value]{A: "provider_name", B: cockpitStr(boardDisplay(rule, "name", ""))}, rt.Tuple2[string, jsonx.Value]{A: "session_id", B: cockpitStr(id)}, rt.Tuple2[string, jsonx.Value]{A: "flow_kind", B: cockpitStr(kind)}, rt.Tuple2[string, jsonx.Value]{A: "auth_url", B: cockpitStr(url)}, rt.Tuple2[string, jsonx.Value]{A: "status", B: cockpitStr("pending")}, rt.Tuple2[string, jsonx.Value]{A: "created_at", B: cockpitStr(liveStamp(h))}})
	if !(s.UserCode == "") {
		obj = tourPut(obj, "user_code", cockpitStr(s.UserCode))
	}
	if !(s.Instructions == "") {
		obj = tourPut(obj, "instructions", cockpitStr(s.Instructions))
	}
	s.Public = obj
	server.Logins.Sessions.Insert(id, s)
	return obj, nil
}

func oauthGet(h *Host, server *StudioMcp, id string) *jsonx.Value {
	oauthTick(h, server)
	found := server.Logins.Sessions.Lookup(id)
	if found == nil {
		return nil
	}
	s := *found
	return new(s.Public)
}

func oauthManual(h *Host, server *StudioMcp, id, code string) (jsonx.Value, error) {
	oauthTick(h, server)
	found := server.Logins.Sessions.Remove(id)
	if found == nil {
		return jsonx.Value{}, DbError{Message: "oauth session \"" + id + "\" not found"}
	}
	s := *found
	defer func() {
		server.Logins.Sessions.Insert(id, s)
	}()
	status := boardDisplay(s.Public, "status", "")
	if status != "pending" && status != "awaiting" {
		return jsonx.Value{}, DbError{Message: "oauth session \"" + id + "\" is not pending/awaiting (status: " + status + ")"}
	}
	parsed, err := pvManualCode(code, s.State)
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := oauthExchange(h, server.DB, s.Rule, OAuthGrant{State: s.State, Verifier: s.Verifier, Redirect: s.Redirect, Code: parsed}); err != nil {
		return jsonx.Value{}, err
	}
	oauthFinish(h, &s, "")
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "status", B: cockpitStr("complete")}}), nil
}
