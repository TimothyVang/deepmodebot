package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_ProviderLoginTest_ProviderCommandsRequireAProviderAndAPIKeyBeforeOpeningTheStudioDatabase(t *testing.T) {
	if rt.Try(providerLoginCommand([]string{"login"})).Err == nil {
		t.Fatal("assert failed: rt.Try(providerLoginCommand([]string{\"login\"})).Err == nil")
	}
	if rt.Try(providerLoginCommand([]string{"apikey", "demo"})).Err == nil {
		t.Fatal("assert failed: rt.Try(providerLoginCommand([]string{\"apikey\", \"demo\"})).Err == nil")
	}
	if rt.Try(providerLoginCommand([]string{"other"})).Err == nil {
		t.Fatal("assert failed: rt.Try(providerLoginCommand([]string{\"other\"})).Err == nil")
	}
	v, err := providerLoginCommand([]string{"login", "demo"})
	if err != nil {
		t.Fatal(err)
	}
	start, ok := v.(ProviderLoginActionStart)
	if !ok {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if start.Value != "demo" {
		t.Fatal("assert failed: start.Value != \"demo\"")
	}
	v2, err := providerLoginCommand([]string{"apikey", "demo", "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	key, ok2 := v2.(ProviderLoginActionKey)
	if !ok2 {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if !(key.Value.Provider == "demo" && key.Value.APIKey == "fixture") {
		t.Fatal("assert failed: !(key.Value.Provider == \"demo\" && key.Value.APIKey == \"fixture\")")
	}
}

func Test_ProviderLoginTest_ProviderHTTPLoginValidatesMethodSizeAndProviderField(t *testing.T) {
	req := HttpRequest{Path: "/api/studio/providers", Raw: []byte(nil), Method: "GET"}
	v, err := providerLoginRequest(req)
	if err != nil {
		t.Fatal(err)
	}
	if v != nil {
		t.Fatal("assert failed: v != nil")
	}
	req.Path = "/api/studio/providers/login"
	result := rt.Try(providerLoginRequest(req))
	if result.Err == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	method := result.Err.(HttpResponse)
	if !(method.Status == 405 && method.Body == `{"error":"POST required"}`) {
		t.Fatal("assert failed: !(method.Status == 405 && method.Body == `{\"error\":\"POST required\"}`)")
	}
	req.Method = "POST"
	for _, body := range []string{"{}", "null", "{", "{\"provider\":false}", `{"provider":""}`} {
		req.Body = body
		result2 := rt.Try(providerLoginRequest(req))
		if result2.Err == nil {
			if !false {
				t.Fatal("assert failed: !false")
			}
			return
		}
		response := result2.Err.(HttpResponse)
		if !(response.Status == 400 && response.Body == `{"error":"provider required"}`) {
			t.Fatal("assert failed: !(response.Status == 400 && response.Body == `{\"error\":\"provider required\"}`)")
		}
	}
	req.Body = `{"provider":"example"}`
	v2, err := providerLoginRequest(req)
	if err != nil {
		t.Fatal(err)
	}
	if v2 == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	start, ok := (*v2).(ProviderLoginActionStart)
	if !ok {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if start.Value != "example" {
		t.Fatal("assert failed: start.Value != \"example\"")
	}
	req.Body = strings.Repeat("x", 1048577)
	result2 := rt.Try(providerLoginRequest(req))
	if result2.Err == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	large := result2.Err.(HttpResponse)
	if !(large.Status == 400 && strings.Contains(large.Body, "length limit exceeded")) {
		t.Fatal("assert failed: !(large.Status == 400 && strings.Contains(large.Body, \"length limit exceeded\"))")
	}
}

func Test_ProviderLoginTest_ProviderHTTPStatusManualCodeAndAPIKeyUseDistinctInputs(t *testing.T) {
	req := HttpRequest{Path: "/api/studio/providers/login/status", Raw: []byte(nil), Method: "GET"}
	req.Query.Insert("session_id", "s1")
	v, err := providerLoginRequest(req)
	if err != nil {
		t.Fatal(err)
	}
	if v == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	status, ok := (*v).(ProviderLoginActionStatus)
	if !ok {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if status.Value != "s1" {
		t.Fatal("assert failed: status.Value != \"s1\"")
	}
	req.Path = "/api/studio/providers/login/code"
	result := rt.Try(providerLoginRequest(req))
	if result.Err == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	method := result.Err.(HttpResponse)
	if !(method.Status == 405 && method.Body == "") {
		t.Fatal("assert failed: !(method.Status == 405 && method.Body == \"\")")
	}
	req.Method = "POST"
	req.Body = `{"session_id":"s2","code":"fixture"}`
	v2, err := providerLoginRequest(req)
	if err != nil {
		t.Fatal(err)
	}
	if v2 == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	code, ok2 := (*v2).(ProviderLoginActionCode)
	if !ok2 {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if !(code.Value.SessionID == "s2" && code.Value.Code == "fixture") {
		t.Fatal("assert failed: !(code.Value.SessionID == \"s2\" && code.Value.Code == \"fixture\")")
	}
	req.Path = "/api/studio/providers/apikey"
	req.Body = `{"provider":"demo","api_key":"fixture"}`
	v3, err := providerLoginRequest(req)
	if err != nil {
		t.Fatal(err)
	}
	if v3 == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	key, ok3 := (*v3).(ProviderLoginActionKey)
	if !ok3 {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if !(key.Value.APIKey == "fixture" && key.Value.Provider == "demo") {
		t.Fatal("assert failed: !(key.Value.APIKey == \"fixture\" && key.Value.Provider == \"demo\")")
	}
	req.Body = `{"provider":"demo","api_key":["fixture"]}`
	result2 := rt.Try(providerLoginRequest(req))
	if result2.Err == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	invalid := result2.Err.(HttpResponse)
	if !(invalid.Status == 400 && !strings.Contains(invalid.Body, "fixture")) {
		t.Fatal("assert failed: !(invalid.Status == 400 && !strings.Contains(invalid.Body, \"fixture\"))")
	}
}

func Test_ProviderLoginTest_ProviderSessionsAndCLIPromptsOmitPrivateState(t *testing.T) {
	input, err := jsonx.Parse(`{"session_id":"s","provider_id":"demo","provider_name":"Demo","flow_kind":"device-code","auth_url":"https://example.test/","user_code":"1234","instructions":"Confirm","error":"","status":"pending","created_at":"2026-01-01","verifier":"private","access_token":"private"}`)
	if err != nil {
		t.Fatal(err)
	}
	session := providerLoginPublic(input)
	if !(!strings.Contains(orderedJSON(session), "private") && session.Lookup("error") == nil) {
		t.Fatal("assert failed: !(!strings.Contains(orderedJSON(session), \"private\") && session.Lookup(\"error\") == nil)")
	}
	if providerLoginPrompt(session) != `Provider: Demo (device-code)
User Code: 1234
Open URL: https://example.test/
Confirm
` {
		t.Fatal("assert failed: providerLoginPrompt(session) != `Provider: Demo (device-code)\nUser Code: 1234\nOpen URL: https://example.test/\nConfirm\n`")
	}
}
