package dmb

import (
	"testing"
)

func Test_HTTP_HTTPParsesQueriesAndRejectsAmbiguousFraming(t *testing.T) {
	found := httpHead("POST /store/items?key=a+b%2B&namespace=x%2Fy HTTP/1.1\r\nHost: localhost\r\nContent-Length: 2")
	if found == nil {
		found = new(HttpRequest{Raw: []byte(nil), Method: "GET", Path: "/"})
	}
	req := *found
	if req.Path != "/store/items" {
		t.Fatal("assert failed: req.Path != \"/store/items\"")
	}
	v, _ := req.Query.Get("key")
	if v != "a b+" {
		t.Fatal("assert failed: v != \"a b+\"")
	}
	v2, _ := req.Query.Get("namespace")
	if v2 != "x/y" {
		t.Fatal("assert failed: v2 != \"x/y\"")
	}
	if httpHead("GET / HTTP/1.1\r\nHost: x\r\nHOST: y") != nil {
		t.Fatal("assert failed: httpHead(\"GET / HTTP/1.1\\r\\nHost: x\\r\\nHOST: y\") != nil")
	}
	if httpHead("GET / HTTP/1.1\r\nBad Key: x") != nil {
		t.Fatal("assert failed: httpHead(\"GET / HTTP/1.1\\r\\nBad Key: x\") != nil")
	}
	if httpHead("GET / HTTP/1.1\r\nKey: x\x7f") != nil {
		t.Fatal("assert failed: httpHead(\"GET / HTTP/1.1\\r\\nKey: x\\x7f\") != nil")
	}
	if httpHead("GET / HTTP/1.1\r\nKey:\tx") == nil {
		t.Fatal("assert failed: httpHead(\"GET / HTTP/1.1\\r\\nKey:\\tx\") == nil")
	}
	if httpHead("POST / HTTP/1.1\r\nContent-Length: 5\r\nTransfer-Encoding: chunked") != nil {
		t.Fatal("assert failed: httpHead(\"POST / HTTP/1.1\\r\\nContent-Length: 5\\r\\nTransfer-Encoding: chunked\") != nil")
	}
}
