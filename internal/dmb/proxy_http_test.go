package dmb

import (
	"testing"
)

func Test_ProxyHTTP_ProxyAcceptsASingleBoundedConfigurationAndValidatesTokenShape(t *testing.T) {
	token := "0123456789abcdef0123456789abcdef0123456789abcdef"
	if proxySetup(`{"rules":{},"token":"`+token+"\"}") == nil {
		t.Fatal("assert failed: proxySetup(`{\"rules\":{},\"token\":\"` + token + \"\\\"}\") == nil")
	}
	if proxySetup(`{"rules":[],"token":"`+token+"\"}") != nil {
		t.Fatal("assert failed: (proxySetup(`{\"rules\":[],\"token\":\"` + token + \"\\\"}\") != nil)")
	}
	if proxySetup(`{"rules":{},"token":"short"}`) != nil {
		t.Fatal("assert failed: (proxySetup(`{\"rules\":{},\"token\":\"short\"}`) != nil)")
	}
	if proxySetup(`{"rules":{},"token":"`+token+"\"}{}") != nil {
		t.Fatal("assert failed: (proxySetup(`{\"rules\":{},\"token\":\"` + token + \"\\\"}{}\") != nil)")
	}
}

func Test_ProxyHTTP_ProxyPreservesAbsoluteURLAndFragmentedBinaryPayload(t *testing.T) {
	frame := HttpFrame{Req: HttpRequest{Raw: []byte(nil), Method: "GET", Path: "/"}, Decoded: []byte(nil)}
	buf := []byte(nil)
	buf = append(buf, "POST https://example.org/p%20q?a=b HTTP/1.1\r\nTransfer-Encoding: chunked\r\n\r\n2\r\n"...)
	if proxyParse(&frame, buf) != 0 {
		t.Fatal("assert failed: proxyParse(&frame, buf) != 0")
	}
	buf = append(buf, []byte{255, 0}...)
	buf = append(buf, "\r\n0\r\n\r\n"...)
	if proxyParse(&frame, buf) != 200 {
		t.Fatal("assert failed: proxyParse(&frame, buf) != 200")
	}
	v, _ := frame.Req.Headers.Get("x-dmb-target-url")
	if v != "https://example.org/p%20q?a=b" {
		t.Fatalf("%s", "assert failed: v != \"https://example.org/p%20q?a=b\"")
	}
	if !(len(frame.Req.Raw) == 2 && frame.Req.Raw[0] == 255) {
		t.Fatal("assert failed: !(len(frame.Req.Raw) == 2 && frame.Req.Raw[0] == 255)")
	}
}

func Test_ProxyHTTP_ProxyLimitsRequestSizeAndRejectsAmbiguousRouting(t *testing.T) {
	frame := HttpFrame{Req: HttpRequest{Raw: []byte(nil), Method: "GET", Path: "/"}, Decoded: []byte(nil)}
	if proxyParse(&frame, []byte("GET /x?q=1 HTTP/1.1\r\nHost: localhost\r\n\r\n")) != 200 {
		t.Fatal("assert failed: proxyParse(&frame, []byte(\"GET /x?q=1 HTTP/1.1\\r\\nHost: localhost\\r\\n\\r\\n\")) != 200")
	}
	if frame.Req.Path != "/x?q=1" {
		t.Fatal("assert failed: frame.Req.Path != \"/x?q=1\"")
	}
	for _, raw := range []string{"GET / HTTP/1.1\r\nA: a\r\na: b", "GET https://example.org/ HTTP/1.1\r\nX-Dmb-Target-Url: https://example.org/"} {
		other := HttpFrame{Req: HttpRequest{Raw: []byte(nil), Method: "GET", Path: "/"}, Decoded: []byte(nil)}
		if proxyParse(&other, []byte(raw+"\r\n\r\n")) != 400 {
			t.Fatal("assert failed: proxyParse(&other, []byte(raw + \"\\r\\n\\r\\n\")) != 400")
		}
	}
	tunnel := HttpFrame{Req: HttpRequest{Raw: []byte(nil), Method: "GET", Path: "/"}, Decoded: []byte(nil)}
	if proxyParse(&tunnel, []byte("CONNECT example.org:443 HTTP/1.1\r\n\r\n")) != 405 {
		t.Fatal("assert failed: proxyParse(&tunnel, []byte(\"CONNECT example.org:443 HTTP/1.1\\r\\n\\r\\n\")) != 405")
	}
	large := HttpFrame{Req: HttpRequest{Raw: []byte(nil), Method: "GET", Path: "/"}, Decoded: []byte(nil)}
	if proxyParse(&large, []byte("POST / HTTP/1.1\r\nContent-Length: 16777217\r\n\r\n")) != 413 {
		t.Fatal("assert failed: proxyParse(&large, []byte(\"POST / HTTP/1.1\\r\\nContent-Length: 16777217\\r\\n\\r\\n\")) != 413")
	}
}
