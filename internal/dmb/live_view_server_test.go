package dmb

import (
	"testing"
)

func Test_LiveViewServer_LiveViewAcceptsTheLinkTokenOnlyForThePageItself(t *testing.T) {
	found := httpHead("GET /?t=secret HTTP/1.1\r\nHost: 127.0.0.1:1")
	if found == nil {
		found = new(HttpRequest{Raw: []byte(nil), Method: "GET", Path: "/"})
	}
	page := *found
	if !(lvAuthorized(page, "secret") && !lvAuthorized(page, "other")) {
		t.Fatal("assert failed: !(lvAuthorized(page, \"secret\") && !lvAuthorized(page, \"other\"))")
	}
	found2 := httpHead("POST /act/say?t=secret HTTP/1.1\r\nHost: 127.0.0.1:1")
	if found2 == nil {
		found2 = new(HttpRequest{Raw: []byte(nil), Method: "GET", Path: "/"})
	}
	act := *found2
	if lvAuthorized(act, "secret") {
		t.Fatal("assert failed: lvAuthorized(act, \"secret\")")
	}
	act.Headers.Insert("x-live-view-token", "secret")
	if !lvAuthorized(act, "secret") {
		t.Fatal("assert failed: !lvAuthorized(act, \"secret\")")
	}
	if lvAuthorized(HttpRequest{Raw: []byte(nil), Method: "GET", Path: "/"}, "secret") {
		t.Fatal("assert failed: lvAuthorized(HttpRequest{Raw: []byte(nil), Method: \"GET\", Path: \"/\"}, \"secret\")")
	}
}
