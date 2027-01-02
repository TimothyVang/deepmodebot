package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_ProviderMapping_ProviderMappingPreservesPreviousFieldsAndUsesTheConfiguredExpirationClock(t *testing.T) {
	var vars rt.Map[string, string]
	vars.Insert("id", "demo")
	if pvTemplate("x={id}/{id}/{unset}", vars) != "x=demo/demo/{unset}" {
		t.Fatal("assert failed: pvTemplate(\"x={id}/{id}/{unset}\", vars) != \"x=demo/demo/{unset}\"")
	}
	spec, err := jsonx.Parse(`{
        "access":{"path":"missing"},"accountId":{"path":"person.id"},
        "email":{"path":"person.email","literal":"fixture@example.invalid"},
        "orgName":{"literal":"Sample"},"orgId":{"path":"person.org"},
        "enterpriseUrl":{"literal":"https://example.invalid"},"expires":{"path":"timer.seconds","skewMs":250}
    }`)
	if err != nil {
		t.Fatal(err)
	}
	body, err := jsonx.Parse(`{"access_token":"synthetic","refresh_token":"","person":{"id":"one","org":"two","email":"other"},"timer":{"seconds":2.5}}`)
	if err != nil {
		t.Fatal(err)
	}
	previous, err := jsonx.Parse(`{"refresh":"previous","projectId":"project","type":"oauth","expires":123}`)
	if err != nil {
		t.Fatal(err)
	}
	mapped := pvMapCredential(spec, body, previous, 1000)
	expected, err := jsonx.Parse(`{"type":"oauth","access":"synthetic","refresh":"previous","accountId":"one",
        "email":"fixture@example.invalid","organizationName":"Sample","organizationId":"two",
        "enterpriseUrl":"https://example.invalid","projectId":"project","expires":3250}`)
	if err != nil {
		t.Fatal(err)
	}
	if !evalJSONEqual(mapped, expected) {
		t.Fatal("assert failed: !evalJSONEqual(mapped, expected)")
	}
	if !(pvJSONPath(body, "") == nil && pvStringPath(body, "timer.seconds") == "") {
		t.Fatal("assert failed: !(pvJSONPath(body, \"\") == nil && pvStringPath(body, \"timer.seconds\") == \"\")")
	}
	basic, err := jsonx.Parse("{\"expires_in\":90}")
	if err != nil {
		t.Fatal(err)
	}
	if pvExpiration(jsonx.Value{}, basic, 1000, 0) != 31000 {
		t.Fatal("assert failed: pvExpiration(jsonx.Value{}, basic, 1000, 0) != 31000")
	}
	v, err := jsonx.Parse("{\"expires\":{}}")
	if err != nil {
		t.Fatal(err)
	}
	if pvExpiration(v, basic, 1000, 0) != 91000 {
		t.Fatal("assert failed: pvExpiration(v, basic, 1000, 0) != 91000")
	}
	v2, err := jsonx.Parse(`{"expires":{"mode":"never"}}`)
	if err != nil {
		t.Fatal(err)
	}
	if pvExpiration(v2, basic, 1000, 123) != 123 {
		t.Fatal("assert failed: pvExpiration(v2, basic, 1000, 123) != 123")
	}
}

func Test_ProviderMapping_ProviderManualEntryRequiresMatchingStateInURLAndFragmentFormats(t *testing.T) {
	v, err := pvManualCode("http://localhost/cb?code=demo%2Btest&state=s1", "s1")
	if err != nil {
		t.Fatal(err)
	}
	if v != "demo+test" {
		t.Fatal("assert failed: v != \"demo+test\"")
	}
	v2, err := pvManualCode(" demo # s1 ", "s1")
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "demo" {
		t.Fatal("assert failed: v2 != \"demo\"")
	}
	v3, err := pvManualCode("demo", "")
	if err != nil {
		t.Fatal(err)
	}
	if v3 != "demo" {
		t.Fatal("assert failed: v3 != \"demo\"")
	}
	for _, invalid := range []string{"demo", "demo#", "#s1", "demo#s2", "http://localhost/cb?code=demo", "http://localhost/cb?code=demo&state=s2"} {
		if rt.Try(pvManualCode(invalid, "s1")).Err == nil {
			t.Fatal("assert failed: rt.Try(pvManualCode(invalid, \"s1\")).Err == nil")
		}
	}
}

func Test_ProviderMapping_ProviderCallbackChecksTargetAndStateBeforeAcceptingErrorsOrCodes(t *testing.T) {
	success := pvCallback("GET /cb?state=s1&code=one%2Btwo HTTP/1.1\r\n", "/cb", "s1")
	code, ok := success.(PvCallbackCode)
	if !(ok && code.Value == "one+two") {
		t.Fatal("assert failed: !(ok && code.Value == \"one+two\")")
	}
	if _, ok := pvCallback("GET /other?state=s1 HTTP/1.1", "/cb", "s1").(PvCallbackNotFound); !ok {
		t.Fatal("assert failed: !ok")
	}
	errorValue := pvCallback("GET /cb?state=s1&error=denied&error_description=try+again HTTP/1.1", "/cb", "s1")
	errorValue2, ok2 := errorValue.(PvCallbackError)
	if !(ok2 && errorValue2.Value == "oauth error: denied try again") {
		t.Fatal("assert failed: !(ok2 && errorValue2.Value == \"oauth error: denied try again\")")
	}
	for _, target := range []string{"//example.invalid/cb", "https://example.invalid/cb", "/cb?state=s2&error=denied", "/cb?state=s1", "/cb?code=demo"} {
		if _, ok := pvCallback("GET "+target+" HTTP/1.1", "/cb", "s1").(PvCallbackBadRequest); !ok {
			t.Fatal("assert failed: !ok")
		}
	}
}
