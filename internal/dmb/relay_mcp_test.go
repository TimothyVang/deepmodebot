package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_RelayMcp_RelayMCPValidatesRequestsBeforeIgnoringNotifications(t *testing.T) {
	v, ok := relayFrame("{").Get("error")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if boardRenderScore(v, "code") != -32700 {
		t.Fatal("assert failed: boardRenderScore(v, \"code\") != -32700")
	}
	v2, ok2 := relayFrame(`{"jsonrpc":"2.0","method":"ping","id":null}`).Get("error")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if boardRenderScore(v2, "code") != -32600 {
		t.Fatal("assert failed: boardRenderScore(v2, \"code\") != -32600")
	}
	if value := relayFrame(`{"jsonrpc":"2.0","method":"ping"}`); !value.IsNull() {
		t.Fatal("assert failed: !value.IsNull()")
	}
	v3, ok3 := relayFrame(`{"jsonrpc":"2.0","method":"ping","id":0}`).Get("result")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if v3.Encode() != "{}" {
		t.Fatal("assert failed: v3.Encode() != \"{}\"")
	}
}

func Test_RelayMcp_RelayMCPDiscoveryAndLegacyNegotiation(t *testing.T) {
	discovery, ok := relayFrame(`{"jsonrpc":"2.0","id":1,"method":"server/discover"}`).Get("result")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if boardDisplay(discovery, "resultType", "") != "result" {
		t.Fatal("assert failed: boardDisplay(discovery, \"resultType\", \"\") != \"result\"")
	}
	if len(cockpitStrings(discovery, "supportedProtocolVersions")) != 4 {
		t.Fatal("assert failed: len(cockpitStrings(discovery, \"supportedProtocolVersions\")) != 4")
	}
	init, ok2 := relayFrame(`{"jsonrpc":"2.0","id":2,"method":"initialize"}`).Get("result")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if boardDisplay(init, "protocolVersion", "") != "2025-11-25" {
		t.Fatal("assert failed: boardDisplay(init, \"protocolVersion\", \"\") != \"2025-11-25\"")
	}
	if init.Lookup("resultType") != nil {
		t.Fatal("assert failed: init.Lookup(\"resultType\") != nil")
	}
	bad := relayFrame(`{"jsonrpc":"2.0","id":3,"method":"ping","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"unsupported"}}}`)
	v, ok3 := bad.Get("error")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if boardRenderScore(v, "code") != -32022 {
		t.Fatal("assert failed: boardRenderScore(v, \"code\") != -32022")
	}
}

func Test_RelayMcp_RelayMCPModernSchemasAndLegacyCacheMetadata(t *testing.T) {
	modern := relayTools(true)
	if boardRenderScore(modern, "ttlMs") != 300000 {
		t.Fatal("assert failed: boardRenderScore(modern, \"ttlMs\") != 300000")
	}
	if relayTools(false).Lookup("ttlMs") != nil {
		t.Fatal("assert failed: relayTools(false).Lookup(\"ttlMs\") != nil")
	}
	tools := rulesRows(modern, "tools")
	if len(tools) != 4 {
		t.Fatal("assert failed: len(tools) != 4")
	}
	schema, ok := tools[2].Get("inputSchema")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if len(cockpitStrings(schema, "required")) != 4 {
		t.Fatal("assert failed: len(cockpitStrings(schema, \"required\")) != 4")
	}
	v, ok2 := schema.Get("properties")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	v2, ok3 := v.Get("op")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if len(cockpitStrings(v2, "enum")) != 8 {
		t.Fatal("assert failed: len(cockpitStrings(v2, \"enum\")) != 8")
	}
}

func Test_RelayMcp_RelayMCPDispatchesWaitsAndReturnsErrorsInContent(t *testing.T) {
	call := relayFrame(`{"jsonrpc":"2.0","id":"q","method":"tools/call","params":{"name":"demo_app_wait","arguments":{"textContains":"Ready"},"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}}}`)
	if boardDisplay(call, "op", "") != "waitFor" {
		t.Fatal("assert failed: boardDisplay(call, \"op\", \"\") != \"waitFor\"")
	}
	v, ok := call.Get("args")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if boardDisplay(v, "textContains", "") != "Ready" {
		t.Fatal("assert failed: boardDisplay(v, \"textContains\", \"\") != \"Ready\"")
	}
	ok2 := relayReply(call, cockpitStr("hello"), "")
	if boardDisplay(ok2, "id", "") != "q" {
		t.Fatal("assert failed: boardDisplay(ok2, \"id\", \"\") != \"q\"")
	}
	v2, ok3 := ok2.Get("result")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if boardDisplay(v2, "resultType", "") != "result" {
		t.Fatal("assert failed: boardDisplay(v2, \"resultType\", \"\") != \"result\"")
	}
	v3, ok4 := ok2.Get("result")
	if !ok4 {
		t.Fatal(rt.NotFound{})
	}
	if boardDisplay(rulesRows(v3, "content")[0], "text", "") != jsonx.Encode("hello") {
		t.Fatal("assert failed: boardDisplay(rulesRows(v3, \"content\")[0], \"text\", \"\") != jsonx.Encode(\"hello\")")
	}
	failed, ok5 := relayReply(call, jsonx.Value{}, "stale").Get("result")
	if !ok5 {
		t.Fatal(rt.NotFound{})
	}
	if !mcpBool(failed, "isError") {
		t.Fatal("assert failed: !mcpBool(failed, \"isError\")")
	}
	if boardDisplay(rulesRows(failed, "content")[0], "text", "") != "stale" {
		t.Fatal("assert failed: boardDisplay(rulesRows(failed, \"content\")[0], \"text\", \"\") != \"stale\"")
	}
}
