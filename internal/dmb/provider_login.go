package dmb

import (
	"time"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type ProviderLoginRequest struct {
	Provider string `json:"provider"`
}

type ProviderCodeRequest struct {
	SessionID string `json:"session_id"`
	Code      string `json:"code"`
}

type ProviderKeyRequest struct {
	Provider string `json:"provider"`
	APIKey   string `json:"api_key"`
}

type ProviderLoginAction interface{ isProviderLoginAction() }

type ProviderLoginActionStart struct{ Value string }
type ProviderLoginActionStatus struct{ Value string }
type ProviderLoginActionCode struct{ Value ProviderCodeRequest }
type ProviderLoginActionKey struct{ Value ProviderKeyRequest }

func (ProviderLoginActionStart) isProviderLoginAction()  {}
func (ProviderLoginActionStatus) isProviderLoginAction() {}
func (ProviderLoginActionCode) isProviderLoginAction()   {}
func (ProviderLoginActionKey) isProviderLoginAction()    {}

func providerLoginRequest(req HttpRequest) (*ProviderLoginAction, error) {
	if req.Path == "/api/studio/providers/login/status" {
		if req.Method != "GET" && req.Method != "HEAD" {
			return nil, HttpResponse{Status: 405, ContentType: ""}
		}
		v, _ := req.Query.Get("session_id")
		return new(ProviderLoginAction(ProviderLoginActionStatus{v})), nil
	}
	if !ciIn([]string{"/api/studio/providers/login", "/api/studio/providers/login/code", "/api/studio/providers/apikey"}, req.Path) {
		return nil, nil
	}
	if req.Method != "POST" {
		if req.Path == "/api/studio/providers/login" {
			return nil, httpError(405, "POST required")
		}
		return nil, HttpResponse{Status: 405, ContentType: ""}
	}
	if len(req.Body) > 1048576 {
		return nil, httpError(400, "length limit exceeded")
	}
	if req.Path == "/api/studio/providers/login" {
		login, err := jsonx.Decode[ProviderLoginRequest](req.Body)
		if err != nil {
			return nil, httpError(400, "provider required")
		}
		if login.Provider == "" {
			return nil, httpError(400, "provider required")
		}
		return new(ProviderLoginAction(ProviderLoginActionStart{login.Provider})), nil
	}
	if req.Path == "/api/studio/providers/login/code" {
		code, err := jsonx.Decode[ProviderCodeRequest](req.Body)
		if err != nil {
			bad := err.(jsonx.Bad)
			return nil, httpError(400, guardJSONError(req.Body, bad))
		}
		return new(ProviderLoginAction(ProviderLoginActionCode{code})), nil
	}
	key, err := jsonx.Decode[ProviderKeyRequest](req.Body)
	if err != nil {
		bad := err.(jsonx.Bad)
		return nil, httpError(400, guardJSONError(req.Body, bad))
	}
	return new(ProviderLoginAction(ProviderLoginActionKey{key})), nil
}

func providerLoginCommand(args []string) (ProviderLoginAction, error) {
	sub, _ := rt.At(args, 0)
	if sub == "login" {
		provider, ok2 := rt.At(args, 1)
		if !ok2 {
			return nil, DbError{Message: "usage: dmb-studio providers login <provider-id>"}
		}
		return ProviderLoginActionStart{provider}, nil
	}
	if sub == "apikey" {
		if len(args) < 3 {
			return nil, DbError{Message: "usage: dmb-studio providers apikey <provider-id> <key>"}
		}
		return ProviderLoginActionKey{ProviderKeyRequest{Provider: args[1], APIKey: args[2]}}, nil
	}
	return nil, DbError{Message: "unknown providers subcommand \"" + sub + "\""}
}

// Only OAuthSession fields are public, even when the provider stores more
// state alongside its in-progress session.
func providerLoginPublic(session jsonx.Value) jsonx.Value {
	var fields rt.Map[string, jsonx.Value]
	for _, key := range []string{"session_id", "provider_id", "provider_name", "flow_kind", "auth_url", "status", "created_at"} {
		fields.Insert(key, cockpitStr(boardDisplay(session, key, "")))
	}
	for _, key2 := range []string{"user_code", "instructions", "error"} {
		value := boardDisplay(session, key2, "")
		if !(value == "") {
			fields.Insert(key2, cockpitStr(value))
		}
	}
	return rulesObj(fields)
}

func providerLoginApply(h *Host, server *StudioMcp, action ProviderLoginAction) (jsonx.Value, error) {
	switch kind := action.(type) {
	case ProviderLoginActionStart:
		v, err := oauthStart(h, server, kind.Value)
		if err != nil {
			return jsonx.Value{}, err
		}
		return providerLoginPublic(v), nil
	case ProviderLoginActionStatus:
		found := oauthGet(h, server, kind.Value)
		if found == nil {
			return jsonx.Value{}, nil
		}
		var current jsonx.Value = *found
		return providerLoginPublic(current), nil
	case ProviderLoginActionCode:
		v, err := oauthManual(h, server, kind.Value.SessionID, kind.Value.Code)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v, nil
	case ProviderLoginActionKey:
		v2, err := oauthApikey(h, server, kind.Value.Provider, kind.Value.APIKey)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v2, nil
	default:
		panic("unreachable")
	}
}

func httpProviderLogin(h *Host, server *StudioMcp, req HttpRequest) *HttpResponse {
	parsed, err := providerLoginRequest(req)
	if err != nil {
		reply := err.(HttpResponse)
		return new(reply)
	}
	if parsed == nil {
		return nil
	}
	result, err := providerLoginApply(h, server, *parsed)
	if err != nil {
		failure := err.(DbError)
		return new(httpError(400, failure.Message))
	}
	if result.IsNull() {
		return new(httpError(404, "session not found"))
	}
	return new(httpJSON(200, orderedJSON(result)))
}

func providerLoginPrompt(session jsonx.Value) string {
	name := boardDisplay(session, "provider_name", "")
	flow := boardDisplay(session, "flow_kind", "")
	code := boardDisplay(session, "user_code", "")
	url := boardDisplay(session, "auth_url", "")
	instructions := boardDisplay(session, "instructions", "")
	text := "Provider: " + name + " (" + flow + ")\n"
	if !(code == "") {
		text += ("User Code: " + code + "\n")
	}
	text += ("Open URL: " + url + "\n")
	if !(instructions == "") {
		text += (instructions + "\n")
	}
	return text
}

func providerLoginRun(h *Host, args []string) error {
	action, err := providerLoginCommand(args)
	if err != nil {
		return err
	}
	v, err := realPath(h, ".")
	if err != nil {
		v = "."
	}
	cfg := studioConfig(h, v)
	if err := httpValidateBind(cfg.BindAddr, httpServerToken(h)); err != nil {
		failure := err.(UsageError)
		return DbError{Message: failure.Message}
	}
	db, err := openStudioDB(h, cfg.DBPath)
	if err != nil {
		return err
	}
	defer func() {
		SqliteClose(db)
	}()
	server := StudioMcp{DB: db, Cfg: cfg, Logins: PvLogins{}, WebhookReplay: HttpWebhookReplay{}}
	defer func() {
		oauthCloseAll(h, &server.Logins)
	}()
	session, err := providerLoginApply(h, &server, action)
	if err != nil {
		return err
	}
	if key, ok := action.(ProviderLoginActionKey); ok {
		if err := h.Stdio.Write([]byte("Saved local API key for " + key.Value.Provider + "\n")); err != nil {
			return err
		}
		return nil
	}
	if err := h.Stdio.Write([]byte(providerLoginPrompt(session))); err != nil {
		return err
	}
	httpOpenBrowser(h, boardDisplay(session, "auth_url", ""))
	if err := h.Stdio.Write([]byte("Waiting for OAuth completion...\n")); err != nil {
		return err
	}
	id := boardDisplay(session, "session_id", "")
	for range 300 {
		h.Clock.Sleep(time.Duration(1) * time.Second)
		current, err := providerLoginApply(h, &server, ProviderLoginActionStatus{id})
		if err != nil {
			return err
		}
		status := boardDisplay(current, "status", "")
		if status == "complete" {
			if err := h.Stdio.Write([]byte("Connected successfully!\n")); err != nil {
				return err
			}
			return nil
		}
		if status == "error" {
			return DbError{Message: "login failed: " + boardDisplay(current, "error", "")}
		}
	}
	return DbError{Message: "login timed out"}
}

func providerLoginCLI(h *Host, args []string) (byte, error) {
	if err := providerLoginRun(h, args); err != nil {
		switch failure := err.(type) {
		case DbError:
			h.Stdio.Eprintln("dmb-studio providers: " + failure.Message)
			return 1, nil
		default:
			return 0, err
		}
	}
	return 0, nil
}
