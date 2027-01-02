package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_RelayClient_RelayClientRejectsMissingOrUnsafeAuthorizationHeaders(t *testing.T) {
	result := rt.TryUnit(relayValidate(0, "token"))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "Expected a loopback port and DMB_RELAY_TOKEN") {
		t.Fatal("assert failed: !(ok && failure.Message == \"Expected a loopback port and DMB_RELAY_TOKEN\")")
	}
	for _, token := range []string{"", " ", "x\nInjected: bad", "abc\r", "abc\x00", "x\x7f"} {
		if rt.TryUnit(relayValidate(1234, token)).Err == nil {
			t.Fatal("assert failed: rt.TryUnit(relayValidate(1234, token)).Err == nil")
		}
	}
	if err := relayValidate(65535, "abc-123"); err != nil {
		t.Fatal(err)
	}
}

func Test_RelayClient_RelayClientRequiresSuccessfulHTTPAndRPCResponses(t *testing.T) {
	result, err := relayResponse("{\"ok\":true,\"result\":\"seen\"}\n200", "secret")
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(result.AsString(), new("seen")) {
		t.Fatal("assert failed: !rt.Equal(result.AsString(), new(\"seen\"))")
	}
	for _, code := range []string{"302", "500"} {
		if rt.Try(relayResponse("{\"ok\":true,\"result\":1}\n"+code, "secret")).Err == nil {
			t.Fatal("assert failed: rt.Try(relayResponse(\"{\\\"ok\\\":true,\\\"result\\\":1}\\n\" + code, \"secret\")).Err == nil")
		}
	}
	result2 := rt.Try(relayResponse("not JSON\n401", "secret"))
	if result2.Err == nil {
		t.Fatal("assert failed: result2.Err == nil")
	}
	failure, ok := result2.Err.(UsageError)
	if !(ok && failure.Message == "Relay authorization failed") {
		t.Fatal("assert failed: !(ok && failure.Message == \"Relay authorization failed\")")
	}
	result3 := rt.Try(relayResponse("{\"ok\":false,\"error\":\"bad secret\"}\n400", "secret"))
	if result3.Err == nil {
		t.Fatal("assert failed: result3.Err == nil")
	}
	failure2, ok2 := result3.Err.(UsageError)
	if !(ok2 && failure2.Message == "bad [redacted]") {
		t.Fatal("assert failed: !(ok2 && failure2.Message == \"bad [redacted]\")")
	}
}
