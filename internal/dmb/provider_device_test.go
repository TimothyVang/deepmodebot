package dmb

import (
	"math"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_ProviderDevice_OAuthDeviceChallengeMapsResponseSelectorsAndPrefersACompleteVerificationURL(t *testing.T) {
	login, err := jsonx.Parse(`{"response":{"userCode":"flow.user","interval":"flow.step","deviceCode":"flow.device"},"instructions":"Enter {user_code}."}`)
	if err != nil {
		t.Fatal(err)
	}
	body, err := jsonx.Parse(`{"flow":{"user":"ABC","device":"private-fixture","step":3.5},"verification_uri_complete":"https://example.invalid/complete","verification_uri":"https://example.invalid/start"}`)
	if err != nil {
		t.Fatal(err)
	}
	challenge := deviceChallenge(login, body)
	if !(challenge.UserCode == "ABC" && challenge.Instructions == "Enter ABC.") {
		t.Fatal("assert failed: !(challenge.UserCode == \"ABC\" && challenge.Instructions == \"Enter ABC.\")")
	}
	if !(challenge.Uri == "https://example.invalid/complete" && challenge.Interval == 3) {
		t.Fatal("assert failed: !(challenge.Uri == \"https://example.invalid/complete\" && challenge.Interval == 3)")
	}
	if challenge.DeviceCode != "private-fixture" {
		t.Fatal("assert failed: challenge.DeviceCode != \"private-fixture\"")
	}
	v2 := jsonx.Value{}
	v, err := jsonx.Parse(`{"verification_uri":"fallback","interval":1}`)
	if err != nil {
		t.Fatal(err)
	}
	plain := deviceChallenge(v2, v)
	if !(plain.Interval == 5 && plain.Uri == "fallback") {
		t.Fatal("assert failed: !(plain.Interval == 5 && plain.Uri == \"fallback\")")
	}
}

func Test_ProviderDevice_OAuthDevicePollHonorsPendingSlowDownAndDeadlineArithmetic(t *testing.T) {
	v, err := deviceWait(5, "token endpoint returned 400: authorization_pending", true)
	if err != nil {
		t.Fatal(err)
	}
	if v != 5 {
		t.Fatal("assert failed: v != 5")
	}
	v2, err := deviceWait(5, "slow_down", false)
	if err != nil {
		t.Fatal(err)
	}
	if v2 != 10 {
		t.Fatal("assert failed: v2 != 10")
	}
	v3, err := deviceWait(10, "token endpoint returned 400: slow_down", true)
	if err != nil {
		t.Fatal(err)
	}
	if v3 != 15 {
		t.Fatal("assert failed: v3 != 15")
	}
	result := rt.Try(deviceWait(5, "access_denied", false))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(DbError)
	if !(ok && failure.Message == "access_denied") {
		t.Fatal("assert failed: !(ok && failure.Message == \"access_denied\")")
	}
	if deviceNext(90, 2) != 2000000090 {
		t.Fatal("assert failed: deviceNext(90, 2) != 2000000090")
	}
	if deviceNext(90, math.MaxInt) != math.MaxInt {
		t.Fatal("assert failed: deviceNext(90, math.MaxInt) != math.MaxInt")
	}
}

func Test_ProviderDevice_OAuthDeviceRequestsSeparateChallengeScopesFromTokenPolling(t *testing.T) {
	h := &Host{}
	h.Env = sys.NewEnv()
	login, err := jsonx.Parse(`{"clientId":{"value":"fixture"},"baseUrl":{"value":"https://example.invalid///"},"scopes":["one","two"]}`)
	if err != nil {
		t.Fatal(err)
	}
	params, vars := deviceParameters(h, login, nil)
	v, ok := params.Get("scope")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if v != "one two" {
		t.Fatal("assert failed: v != \"one two\"")
	}
	v2, ok2 := params.Get("client_id")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if v2 != "fixture" {
		t.Fatal("assert failed: v2 != \"fixture\"")
	}
	v3, ok3 := vars.Get("base")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if !(v3 == "https://example.invalid" && !params.Has("device_code")) {
		t.Fatal("assert failed: !(v3 == \"https://example.invalid\" && !params.Has(\"device_code\"))")
	}
	poll, fields := deviceParameters(h, login, new("dummy"))
	v4, ok4 := poll.Get("device_code")
	if !ok4 {
		t.Fatal(rt.NotFound{})
	}
	if v4 != "dummy" {
		t.Fatal("assert failed: v4 != \"dummy\"")
	}
	v5, ok5 := fields.Get("device_code")
	if !ok5 {
		t.Fatal(rt.NotFound{})
	}
	if v5 != "dummy" {
		t.Fatal("assert failed: v5 != \"dummy\"")
	}
	if poll.Has("scope") {
		t.Fatal("assert failed: poll.Has(\"scope\")")
	}
	v6, ok6 := poll.Get("grant_type")
	if !ok6 {
		t.Fatal(rt.NotFound{})
	}
	if v6 != "urn:ietf:params:oauth:grant-type:device_code" {
		t.Fatal("assert failed: v6 != \"urn:ietf:params:oauth:grant-type:device_code\"")
	}
}
