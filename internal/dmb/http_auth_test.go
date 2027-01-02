package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_HTTPAuth_StudioBindingRequiresAuthenticationOffLoopbackAndCORSMatchesTheActualPort(t *testing.T) {
	for _, addr := range []string{"127.0.0.1:8765", "127.1.2.3:0", "localhost:8765", "[::1]:8765", "[0:0:0:0:0:0:0:1]:8765"} {
		if err := httpValidateBind(addr, ""); err != nil {
			t.Fatal(err)
		}
	}
	for _, addr2 := range []string{"0.0.0.0:8765", "[::]:8765", "192.168.1.10:8765", "example.com:8765", "[::1]invalid", ""} {
		if rt.TryUnit(httpValidateBind(addr2, "  ")).Err == nil {
			t.Fatal("assert failed: rt.TryUnit(httpValidateBind(addr2, \"  \")).Err == nil")
		}
		if err := httpValidateBind(addr2, "test"); err != nil {
			t.Fatal(err)
		}
	}
	for _, origin := range []string{"http://localhost:8765", "https://127.0.0.1:8765", "http://[::1]:8765"} {
		if !httpAllowedOrigin(origin, "127.0.0.1:8765") {
			t.Fatal("assert failed: !httpAllowedOrigin(origin, \"127.0.0.1:8765\")")
		}
		if httpAllowedOrigin(origin, "127.0.0.1:0") {
			t.Fatal("assert failed: httpAllowedOrigin(origin, \"127.0.0.1:0\")")
		}
	}
	for _, origin2 := range []string{"https://example.com:8765", "http://localhost:3000", "http://127.0.0.2:8765", "ftp://localhost:8765", "null", "http://local\nhost:8765"} {
		if httpAllowedOrigin(origin2, "127.0.0.1:8765") {
			t.Fatal("assert failed: httpAllowedOrigin(origin2, \"127.0.0.1:8765\")")
		}
	}
	if !httpAllowedOrigin("https://localhost", "localhost:443") {
		t.Fatal("assert failed: !httpAllowedOrigin(\"https://localhost\", \"localhost:443\")")
	}
	if !httpAllowedOrigin("http://localhost", "localhost:80") {
		t.Fatal("assert failed: !httpAllowedOrigin(\"http://localhost\", \"localhost:80\")")
	}
}

func Test_HTTPAuth_StudioChecksHostBeforePreflightAndRetainsAllowedOriginsOnAuthorizationErrors(t *testing.T) {
	addr := "127.0.0.1:8765"
	req := HttpRequest{Path: "/api/studio/events", Raw: []byte(nil), Method: "GET"}
	missing, _ := httpAccess(req, addr, "test")
	found := missing
	if found == nil {
		found = new(HttpResponse{Status: 200, ContentType: "application/json"})
	}
	if !strings.Contains(found.Body, "missing host header") {
		t.Fatal("assert failed: !strings.Contains(found.Body, \"missing host header\")")
	}
	req.Headers.Insert("host", "local host")
	invalid, _ := httpAccess(req, addr, "test")
	found2 := invalid
	if found2 == nil {
		found2 = new(HttpResponse{Status: 200, ContentType: "application/json"})
	}
	if !strings.Contains(found2.Body, "invalid host header") {
		t.Fatal("assert failed: !strings.Contains(found2.Body, \"invalid host header\")")
	}
	req.Headers.Insert("host", "localhost")
	req.Headers.Insert("origin", "http://localhost:8765")
	denied, cors := httpAccess(req, addr, "test")
	found3 := denied
	if found3 == nil {
		found3 = new(HttpResponse{Status: 200, ContentType: "application/json"})
	}
	if !(found3.Status == 401 && cors == "http://localhost:8765") {
		t.Fatal("assert failed: !(found3.Status == 401 && cors == \"http://localhost:8765\")")
	}
	req.Method = "OPTIONS"
	preflight, allowed := httpAccess(req, addr, "test")
	found4 := preflight
	if found4 == nil {
		found4 = new(HttpResponse{Status: 200, ContentType: "application/json"})
	}
	if !(found4.Status == 204 && allowed == cors) {
		t.Fatal("assert failed: !(found4.Status == 204 && allowed == cors)")
	}
	req.Headers.Insert("origin", "http://localhost:3000")
	failed, empty := httpAccess(req, addr, "test")
	found5 := failed
	if found5 == nil {
		found5 = new(HttpResponse{Status: 200, ContentType: "application/json"})
	}
	if found5.Status != 403 {
		t.Fatal("assert failed: found5.Status != 403")
	}
	found6 := failed
	if found6 == nil {
		found6 = new(HttpResponse{Status: 200, ContentType: "application/json"})
	}
	if !(found6.Body == "" && empty == "") {
		t.Fatal("assert failed: !(found6.Body == \"\" && empty == \"\")")
	}
	req.Method = "POST"
	req.Headers.Insert("authorization", "Bearer test")
	blocked, _ := httpAccess(req, addr, "test")
	found7 := blocked
	if found7 == nil {
		found7 = new(HttpResponse{Status: 200, ContentType: "application/json"})
	}
	if !strings.Contains(found7.Body, "cross-origin mutating request blocked") {
		t.Fatal("assert failed: !strings.Contains(found7.Body, \"cross-origin mutating request blocked\")")
	}
	req.Path = "/webhooks/example"
	webhook, _ := httpAccess(req, addr, "test")
	if webhook != nil {
		t.Fatal("assert failed: (webhook != nil)")
	}
}

func Test_HTTPAuth_StudioRemoteWildcardHostRequiresTokenEvenOnPublicRoutes(t *testing.T) {
	req := HttpRequest{Path: "/health", Raw: []byte(nil), Method: "GET"}
	addr := "0.0.0.0:8765"
	publicGet, _ := httpAccess(req, addr, "test")
	if publicGet != nil {
		t.Fatal("assert failed: (publicGet != nil)")
	}
	req.Headers.Insert("host", "studio.lan:8765")
	forbidden, _ := httpAccess(req, addr, "test")
	found := forbidden
	if found == nil {
		found = new(HttpResponse{Status: 200, ContentType: "application/json"})
	}
	if found.Status != 403 {
		t.Fatal("assert failed: found.Status != 403")
	}
	req.Headers.Insert("x-api-key", "test")
	publicKey, _ := httpAccess(req, addr, "test")
	if publicKey != nil {
		t.Fatal("assert failed: (publicKey != nil)")
	}
	req.Path = "/private"
	req.Headers.Insert("authorization", "Bearer fail")
	bad, _ := httpAccess(req, addr, "test")
	found2 := bad
	if found2 == nil {
		found2 = new(HttpResponse{Status: 200, ContentType: "application/json"})
	}
	if found2.Status != 401 {
		t.Fatal("assert failed: found2.Status != 401")
	}
	for _, header := range []string{"Bearer test", "test", "Bearer "} {
		req.Headers.Insert("authorization", header)
		ok, _ := httpAccess(req, addr, "test")
		if ok != nil {
			t.Fatal("assert failed: (ok != nil)")
		}
	}
}
