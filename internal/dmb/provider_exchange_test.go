package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_ProviderExchange_OAuthGrantsUseOnlyConfiguredFieldsAndFormEscaping(t *testing.T) {
	h := &Host{}
	h.Env = sys.NewEnv()
	login, err := jsonx.Parse(`{
            "clientId":{"value":"Y2xpZW50","encoding":"base64"},
            "clientSecret":{"value":"fallback","env":["EXAMPLE_UNUSED","DEMO_OVERRIDE"]},
            "baseUrl":{"value":"https://example.invalid/"}
        }`)
	if err != nil {
		t.Fatal(err)
	}
	h.Env.Set("DEMO_OVERRIDE", "  sample  ")
	vars := oauthVars(h, login)
	v, _ := vars.Get("client_id")
	if v != "client" {
		t.Fatal("assert failed: v != \"client\"")
	}
	v2, _ := vars.Get("client_secret")
	if v2 != "sample" {
		t.Fatal("assert failed: v2 != \"sample\"")
	}
	v3, _ := vars.Get("base")
	if v3 != "https://example.invalid" {
		t.Fatal("assert failed: v3 != \"https://example.invalid\"")
	}
	vars.Insert("state", "s1")
	vars.Insert("code", "demo code")
	vars.Insert("code_verifier", "verifier")
	vars.Insert("redirect_uri", "http://localhost/callback")
	spec, err := jsonx.Parse(`{
            "url":{"value":"{base}/token"},"params":{"state":"{state}","empty":""},"headers":{"X-Client":"{client_id}"}
        }`)
	if err != nil {
		t.Fatal(err)
	}
	params := oauthGrant(spec, vars, false, "", true)
	v4, _ := params.Get("code_verifier")
	if v4 != "verifier" {
		t.Fatal("assert failed: v4 != \"verifier\"")
	}
	if oauthGrant(spec, vars, false, "", false).Has("code_verifier") {
		t.Fatal("assert failed: oauthGrant(spec, vars, false, \"\", false).Has(\"code_verifier\")")
	}
	if pvFormEncode("a+b ~*é") != "a%2Bb+%7E*%C3%A9" {
		t.Fatalf("%s", "assert failed: pvFormEncode(\"a+b ~*é\") != \"a%2Bb+%7E*%C3%A9\"")
	}
	form := oauthBody(params, false)
	if !(strings.Contains(form, "code=demo+code") && strings.Contains(form, "state=s1") && !strings.Contains(form, "empty=")) {
		t.Fatal("assert failed: !(strings.Contains(form, \"code=demo+code\") && strings.Contains(form, \"state=s1\") && !strings.Contains(form, \"empty=\"))")
	}
	json, err := jsonx.Parse(oauthBody(params, true))
	if err != nil {
		t.Fatal(err)
	}
	if json.Lookup("empty") == nil {
		t.Fatal("assert failed: json.Lookup(\"empty\") == nil")
	}
	config, err := oauthPostConfig(h, spec, params, vars)
	if err != nil {
		t.Fatal(err)
	}
	if !(strings.Contains(config, "https://example.invalid/token") && strings.Contains(config, "X-Client: client")) {
		t.Fatal("assert failed: !(strings.Contains(config, \"https://example.invalid/token\") && strings.Contains(config, \"X-Client: client\"))")
	}
	if !strings.Contains(config, "application/x-www-form-urlencoded") {
		t.Fatal("assert failed: !strings.Contains(config, \"application/x-www-form-urlencoded\")")
	}
	vars.Insert("refresh_token", "rotation")
	refresh := oauthGrant(spec, vars, true, "team", false)
	v5, _ := refresh.Get("grant_type")
	if v5 != "refresh_token" {
		t.Fatal("assert failed: v5 != \"refresh_token\"")
	}
	v6, _ := refresh.Get("organization_id")
	if v6 != "team" {
		t.Fatal("assert failed: v6 != \"team\"")
	}
	if !(!refresh.Has("code_verifier") && !refresh.Has("redirect_uri")) {
		t.Fatal("assert failed: !(!refresh.Has(\"code_verifier\") && !refresh.Has(\"redirect_uri\"))")
	}
}

func Test_ProviderExchange_OAuthResponsesRetainDevicePollingSignalsWithoutExposingBodies(t *testing.T) {
	success, err := oauthTokenReply("{\"ok\":true}\n200")
	if err != nil {
		t.Fatal(err)
	}
	if !mcpBool(success, "ok") {
		t.Fatal("assert failed: !mcpBool(success, \"ok\")")
	}
	for _, code := range []string{"slow_down", "authorization_pending", "invalid_grant"} {
		raw := `{"error":"` + code + "\",\"detail\":\"private\"}\n400"
		result := rt.Try(oauthTokenReply(raw))
		if result.Err == nil {
			if !false {
				t.Fatal("assert failed: !false")
			}
			continue
		}
		failure, ok := result.Err.(DbError)
		if !ok {
			if !false {
				t.Fatal("assert failed: !false")
			}
			continue
		}
		if strings.Contains(failure.Message, "private") {
			t.Fatal("assert failed: strings.Contains(failure.Message, \"private\")")
		}
		if strings.Contains(failure.Message, code) != (code != "invalid_grant") {
			t.Fatal("assert failed: strings.Contains(failure.Message, code) != (code != \"invalid_grant\")")
		}
	}
	if rt.Try(oauthTokenReply("not JSON\n200")).Err == nil {
		t.Fatal("assert failed: rt.Try(oauthTokenReply(\"not JSON\\n200\")).Err == nil")
	}
	if rt.Try(oauthURLConfig("http://example.invalid/token")).Err == nil {
		t.Fatal("assert failed: rt.Try(oauthURLConfig(\"http://example.invalid/token\")).Err == nil")
	}
	if rt.Try(oauthURLConfig("https://example.invalid/token\nextra")).Err == nil {
		t.Fatal("assert failed: rt.Try(oauthURLConfig(\"https://example.invalid/token\\nextra\")).Err == nil")
	}
}

func Test_ProviderExchange_StudioSavesSyntheticOAuthIdentityAndAPIKeyWithoutReturningPrivateFields(t *testing.T) {
	h := &Host{}
	h.Clock = sys.FixedClock()
	db, err := openDB(":memory:", false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		SqliteClose(db)
	}()
	if err := migrateStudioDB(db); err != nil {
		t.Fatal(err)
	}
	server := StudioMcp{
		DB: db,
		Cfg: StudioConfig{
			BindAddr:         "127.0.0.1:8765",
			UseSubscription:  true,
			DefaultHarness:   "auto",
			AllowedHarnesses: []string{"agy", "claude", "codex", "omp", "direct"},
			HarnessPriority:  []string{"agy", "claude", "codex", "omp", "direct"},
			DefaultSandbox:   "worktree",
			MaxIterations:    8,
			MaxRejections:    12,
			StallLimit:       3,
		},
		Logins:        PvLogins{},
		WebhookReplay: HttpWebhookReplay{},
	}
	if rt.Try(oauthApikey(h, &server, "demo", "   ")).Err == nil {
		t.Fatal("assert failed: rt.Try(oauthApikey(h, &server, \"demo\", \"   \")).Err == nil")
	}
	response, err := oauthApikey(h, &server, "demo", "  example  ")
	if err != nil {
		t.Fatal(err)
	}
	if orderedJSON(response) != `{"ok":true,"provider":"demo"}` {
		t.Fatal("assert failed: orderedJSON(response) != `{\"ok\":true,\"provider\":\"demo\"}`")
	}
	cred, err := jsonx.Parse(`{"type":"oauth","email":"test@example.invalid","accountId":"account"}`)
	if err != nil {
		t.Fatal(err)
	}
	if err := oauthPersist(h, db, "demo", "oauth", cred); err != nil {
		t.Fatal(err)
	}
	v, err := scalar(db, "SELECT count(*) FROM local_credentials")
	if err != nil {
		t.Fatal(err)
	}
	if v != 2 {
		t.Fatal("assert failed: v != 2")
	}
	v2, err := scalar(db, "SELECT count(*) FROM local_credentials WHERE credential_type='api_key' AND json_extract(data_json,'$.key')='example'")
	if err != nil {
		t.Fatal(err)
	}
	if v2 != 1 {
		t.Fatal("assert failed: v2 != 1")
	}
	v3, err := scalar(db, "SELECT count(*) FROM local_credentials WHERE credential_type='oauth' AND identity_key='test@example.invalid'")
	if err != nil {
		t.Fatal(err)
	}
	if v3 != 1 {
		t.Fatal("assert failed: v3 != 1")
	}
}
