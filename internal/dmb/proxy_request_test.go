package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_ProxyRequest_BoxRulesPermitExactHTTPSOriginsOnly(t *testing.T) {
	rules, err := jsonx.Parse(`{"Api.Example.com":{"X-Test":"one"}}`)
	if err != nil {
		t.Fatal(err)
	}
	if !proxyRulesValid(rules) {
		t.Fatal("assert failed: !proxyRulesValid(rules)")
	}
	if proxyDenial("http://127.0.0.1:1/", rules) != "secret proxy only permits https:// targets" {
		t.Fatal("assert failed: proxyDenial(\"http://127.0.0.1:1/\", rules) != \"secret proxy only permits https:// targets\"")
	}
	if proxyDenial("https://127.0.0.1:1/", rules) != "host \"127.0.0.1\" not in secret proxy allowlist" {
		t.Fatal("assert failed: proxyDenial(\"https://127.0.0.1:1/\", rules) != \"host \\\"127.0.0.1\\\" not in secret proxy allowlist\"")
	}
	v, err := rt.Text(proxyError(407, "unauthorized secret proxy request", false))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(v, "\r\n\r\nunauthorized secret proxy request") {
		t.Fatal("assert failed: !strings.HasSuffix(v, \"\\r\\n\\r\\nunauthorized secret proxy request\")")
	}
	if proxyInjected(rules, "api.example.com") == nil {
		t.Fatal("assert failed: proxyInjected(rules, \"api.example.com\") == nil")
	}
	if proxyInjected(rules, "sub.api.example.com") != nil {
		t.Fatal("assert failed: proxyInjected(rules, \"sub.api.example.com\") != nil")
	}
	for _, raw := range []string{"{\"*.example.com\":{}}", `{"api.example.com":{"Host":"other.example"}}`, `{"api.example.com":{"X-Test":"bad\r\nvalue"}}`, `{"api.example.com":{"A":"one","a":"two"}}`, "{\"127.0.0.1\":{}}", `{"a.example":{},"A.example":{}}`} {
		v2, err := jsonx.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		if proxyRulesValid(v2) {
			t.Fatal("assert failed: proxyRulesValid(v2)")
		}
	}
	if !rt.Equal(proxyDestination("https://Api.Example.com:443?q=1"), new(rt.Tuple2[string, string]{A: "api.example.com", B: "https://api.example.com/?q=1"})) {
		t.Fatal("assert failed: !rt.Equal(proxyDestination(\"https://Api.Example.com:443?q=1\"), new(rt.Tuple2[string, string]{A: \"api.example.com\", B: \"https://api.example.com/?q=1\"}))")
	}
	for _, url := range []string{"http://api.example.com", "https://user@api.example.com", "https://api.example.com:8443/", "https://api.example.com:443:443", "https://api.example.com\\other", "https://api.example.com/\n"} {
		if proxyDestination(url) != nil {
			t.Fatal("assert failed: proxyDestination(url) != nil")
		}
	}
}

func Test_ProxyRequest_ProxyRejectsAnEntireDNSAnswerSetIfOneAddressIsPrivateOrTransitional(t *testing.T) {
	if !rt.Equal(proxyPinned([]string{"93.184.216.34"}), new("93.184.216.34")) {
		t.Fatal("assert failed: !rt.Equal(proxyPinned([]string{\"93.184.216.34\"}), new(\"93.184.216.34\"))")
	}
	if proxyPinned([]string{"2606:4700:4700::1111"}) == nil {
		t.Fatal("assert failed: proxyPinned([]string{\"2606:4700:4700::1111\"}) == nil")
	}
	if proxyPinned([]string{}) != nil {
		t.Fatal("assert failed: proxyPinned([]string{}) != nil")
	}
	for _, ip := range []string{"127.0.0.1", "10.0.1.2", "169.254.169.254", "100.64.0.1", "::1", "::ffff:127.0.0.1", "64:ff9b::1", "2001:0::1", "2002:7f00::1", "fe80::1", "invalid"} {
		if proxyPinned([]string{"93.184.216.34", ip}) != nil {
			t.Fatal("assert failed: proxyPinned([]string{\"93.184.216.34\", ip}) != nil")
		}
	}
}

func Test_ProxyRequest_ProxyKeepsItsAuthenticationAndConnectionHeadersOutOfTheInjectedRequest(t *testing.T) {
	req := HttpRequest{Method: "POST", Body: "@literal", Raw: []byte(nil), Path: "/"}
	req.Headers.Insert("proxy-authorization", "Bearer box-test")
	if !proxyAuthenticated("box-test", req) {
		t.Fatal("assert failed: !proxyAuthenticated(\"box-test\", req)")
	}
	req.Headers.Insert("x-dmb-proxy-token", "different")
	if proxyAuthenticated("box-test", req) {
		t.Fatal("assert failed: proxyAuthenticated(\"box-test\", req)")
	}
	if proxyAuthenticated("", req) {
		t.Fatal("assert failed: proxyAuthenticated(\"\", req)")
	}
	req.Headers.Insert("authorization", "replaced")
	req.Headers.Insert("connection", "X-Hop, another")
	req.Headers.Insert("x-hop", "discard")
	req.Headers.Insert("x-keep", "permitted")
	req.Headers.Insert("host", "discard")
	var injected rt.Map[string, string]
	injected.Insert("authorization", "rule-test")
	config := rt.Or(proxyConfig(req, "https://api.example.com/", injected), "")
	if !(strings.Contains(config, "authorization: rule-test") && strings.Contains(config, "x-keep: permitted")) {
		t.Fatal("assert failed: !(strings.Contains(config, \"authorization: rule-test\") && strings.Contains(config, \"x-keep: permitted\"))")
	}
	if !strings.Contains(config, "data-raw = \"@literal\"") {
		t.Fatal("assert failed: !strings.Contains(config, \"data-raw = \\\"@literal\\\"\")")
	}
	for _, value := range []string{"box-test", "different", "replaced", "discard", "X-Hop"} {
		if strings.Contains(config, value) {
			t.Fatal("assert failed: strings.Contains(config, value)")
		}
	}
	req.Raw = append(req.Raw, 255)
	if proxyConfig(req, "https://api.example.com/", injected) != nil {
		t.Fatal("assert failed: proxyConfig(req, \"https://api.example.com/\", injected) != nil")
	}
}

func Test_ProxyRequest_ProxyResponsePreservesBinaryBytesAndRebuildsFramingAfterRemovingHopHeaders(t *testing.T) {
	raw := []byte(nil)
	raw = append(raw, "HTTP/1.1 100 Continue\r\n\r\nHTTP/2 201\r\nConnection: x-hop\r\nX-Hop: hidden\r\nTransfer-Encoding: chunked\r\nX-Keep: yes\r\n\r\n"...)
	raw = append(raw, 0)
	raw = append(raw, 255)
	found := proxyReply(raw, false)
	if found == nil {
		found = new([]byte(nil))
	}
	out := *found
	if !(len(out) > 2) {
		t.Fatal("assert failed: !(len(out) > 2)")
	}
	if !(out[len(out)-1] == 255 && out[len(out)-2] == 0) {
		t.Fatal("assert failed: !(out[len(out) - 1] == 255 && out[len(out) - 2] == 0)")
	}
	text, err := rt.Text(out[0:(len(out) - 2)])
	if err != nil {
		t.Fatal(err)
	}
	if text != "HTTP/1.1 201 Response\r\nConnection: close\r\nx-keep: yes\r\nContent-Length: 2\r\n\r\n" {
		t.Fatal("assert failed: text != \"HTTP/1.1 201 Response\\r\\nConnection: close\\r\\nx-keep: yes\\r\\nContent-Length: 2\\r\\n\\r\\n\"")
	}
	if proxyReply([]byte(nil), false) != nil {
		t.Fatal("assert failed: proxyReply([]byte(nil), false) != nil")
	}
}
