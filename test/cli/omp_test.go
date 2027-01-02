package main

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_Omp_MCPRepliesFollowRequestIDsAndRejectDuplicateReplies(t *testing.T) {
	v, err := parse("1")
	if err != nil {
		t.Fatal(err)
	}
	v2, err := parse("\"a\"")
	if err != nil {
		t.Fatal(err)
	}
	ids := []jsonx.Value{v, v2}
	a := "{\"id\":\"a\",\"jsonrpc\":\"2.0\"}\n"
	b := "{\"id\":1,\"jsonrpc\":\"2.0\"}\n"
	ordered, err := orderReplies(ids, a+b)
	if err != nil {
		t.Fatal(err)
	}
	v3, err := field(ordered[0], "id")
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(v3, ids[0]) {
		t.Fatal("assert failed: !rt.Equal(v3, ids[0])")
	}
	if rt.Try(orderReplies(ids, a+a)).Err == nil {
		t.Fatal("assert failed: rt.Try(orderReplies(ids, a + a)).Err == nil")
	}
	if rt.Try(orderReplies(ids, a)).Err == nil {
		t.Fatal("assert failed: rt.Try(orderReplies(ids, a)).Err == nil")
	}
}
