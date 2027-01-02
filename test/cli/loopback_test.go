package main

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_Loopback_LoopbackWaitsForAFullBodyAndMatchesHeaderNamesWithoutCase(t *testing.T) {
	head := "POST /fixture HTTP/1.1\r\nContent-Length: 2\r\nX-Tag: a:b\r\n\r\n"
	v, err := localParse(head + "{")
	if err != nil {
		t.Fatal(err)
	}
	if v != nil {
		t.Fatal("assert failed: v != nil")
	}
	v2, err := localParse(head + "{}")
	if err != nil {
		t.Fatal(err)
	}
	if v2 == nil {
		t.Fatal(Failure{Message: "missing test request"})
	}
	req := *v2
	if !(req.Method == "POST" && req.Body == "{}" && rt.Equal(localHeader(req, "x-tag"), new("a:b"))) {
		t.Fatal("assert failed: !(req.Method == \"POST\" && req.Body == \"{}\" && rt.Equal(localHeader(req, \"x-tag\"), new(\"a:b\")))")
	}
	if rt.Try(localParse(head+"{}x")).Err == nil {
		t.Fatal("assert failed: rt.Try(localParse(head + \"{}x\")).Err == nil")
	}
}
