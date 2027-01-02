package main

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_ThreadHTTP_ArenaHTTPRepliesPreserveTheBodyAndRejectATruncatedPayload(t *testing.T) {
	header := "HTTP/1.1 200 OK\r\nContent-Length: 6\r\nCache-Control: no-store\r\n\r\n"
	response, err := threadResponse(header + "a\r\n\r\nb")
	if err != nil {
		t.Fatal(err)
	}
	if !(response.Target == "200" && response.Body == "a\r\n\r\nb") {
		t.Fatal("assert failed: !(response.Target == \"200\" && response.Body == \"a\\r\\n\\r\\nb\")")
	}
	if !rt.Equal(localHeader(response, "cache-control"), new("no-store")) {
		t.Fatal("assert failed: !rt.Equal(localHeader(response, \"cache-control\"), new(\"no-store\"))")
	}
	if rt.Try(threadResponse(header+"short")).Err == nil {
		t.Fatal("assert failed: rt.Try(threadResponse(header + \"short\")).Err == nil")
	}
}
