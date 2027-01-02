package dmb

import (
	"testing"
)

func Test_BenchHTTP_HTTPBenchmarksParseIPv6AndWaitForChunkTrailers(t *testing.T) {
	endpoint, err := benchURL("http://[::1]:8080/a")
	if err != nil {
		t.Fatal(err)
	}
	if !(endpoint.Host == "[::1]" && endpoint.Port == 8080 && endpoint.Path == "/a") {
		t.Fatal("assert failed: !(endpoint.Host == \"[::1]\" && endpoint.Port == 8080 && endpoint.Path == \"/a\")")
	}
	state := BenchFrame{}
	data := "HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n1;tag\r\nx\r\n0\r\nX-Test: 1\r\n"
	v, err := benchResponse(&state, []byte(data), false)
	if err != nil {
		t.Fatal(err)
	}
	if v {
		t.Fatal("assert failed: v")
	}
	v2, err := benchResponse(&state, []byte(data+"\r\n"), false)
	if err != nil {
		t.Fatal(err)
	}
	if !v2 {
		t.Fatal("assert failed: !v2")
	}
}
