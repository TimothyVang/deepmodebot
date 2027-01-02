package dmb

import (
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func relayVersions() []string {
	return []string{"2026-07-28", "2025-11-25", "2025-03-26", "2024-11-05"}
}

func relayServerInfo() jsonx.Value {
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "name", B: cockpitStr("demo-app-relay")}, rt.Tuple2[string, jsonx.Value]{A: "version", B: cockpitStr("2.0.0")}})
}

func relayRpcError(id jsonx.Value, code int32, message string) jsonx.Value {
	v, err := jsonx.Parse(strconv.Itoa(int(code)))
	if err != nil {
		v = jsonx.Value{}
	}
	fields := []rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "code", B: v}, rt.Tuple2[string, jsonx.Value]{A: "message", B: cockpitStr(message)}}
	if code == -32022 {
		fields = append(fields, rt.Tuple2[string, jsonx.Value]{A: "data", B: cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "supportedProtocolVersions", B: modelList(relayVersions())}})})
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "jsonrpc", B: cockpitStr("2.0")}, rt.Tuple2[string, jsonx.Value]{A: "id", B: id}, rt.Tuple2[string, jsonx.Value]{A: "error", B: cockpitObject(fields)}})
}

func relayRpcResult(id jsonx.Value, modern bool, body jsonx.Value) jsonx.Value {
	var result jsonx.Value = body
	if modern {
		meta := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "io.modelcontextprotocol/serverInfo", B: relayServerInfo()}})
		result = tourPut(tourPut(body, "resultType", cockpitStr("result")), "_meta", meta)
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "jsonrpc", B: cockpitStr("2.0")}, rt.Tuple2[string, jsonx.Value]{A: "id", B: id}, rt.Tuple2[string, jsonx.Value]{A: "result", B: result}})
}

func relayInitialize(params jsonx.Value, discover bool) jsonx.Value {
	version := boardDisplay(params, "protocolVersion", "")
	if !ciIn(relayVersions(), version) {
		version = "2025-11-25"
	}
	if discover {
		version = "2026-07-28"
	}
	capabilities := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "tools", B: cockpitObject([]rt.Tuple2[string, jsonx.Value]{})}})
	fields := []rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "protocolVersion", B: cockpitStr(version)}, rt.Tuple2[string, jsonx.Value]{A: "capabilities", B: capabilities}, rt.Tuple2[string, jsonx.Value]{A: "serverInfo", B: relayServerInfo()}}
	if discover {
		fields = append(fields, rt.Tuple2[string, jsonx.Value]{A: "supportedProtocolVersions", B: modelList(relayVersions())})
	}
	return cockpitObject(fields)
}

func relayCallFrame(id jsonx.Value, modern bool, params jsonx.Value) jsonx.Value {
	name := boardDisplay(params, "name", "")
	var op string
	switch name {
	case "demo_app_targets":
		op = "targets"
	case "demo_app_observe":
		op = "observe"
	case "demo_app_act":
		op = "act"
	case "demo_app_wait":
		op = "waitFor"
	default:
		return relayRpcError(id, -32602, "Unknown tool: "+name)
	}
	args, _ := params.Get("arguments")
	if !args.IsObject() && !args.IsList() {
		args = cockpitObject([]rt.Tuple2[string, jsonx.Value]{})
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "id", B: id}, rt.Tuple2[string, jsonx.Value]{A: "modern", B: jsonx.Bool(modern)}, rt.Tuple2[string, jsonx.Value]{A: "op", B: cockpitStr(op)}, rt.Tuple2[string, jsonx.Value]{A: "args", B: args}})
}

// Notifications yield null. Only valid calls reach the adapter.
func relayFrame(line string) jsonx.Value {
	msg, err := jsonx.Parse(line)
	if err != nil {
		return relayRpcError(jsonx.Value{}, -32700, "Parse error")
	}
	if boardDisplay(msg, "jsonrpc", "") != "2.0" {
		return relayRpcError(jsonx.Value{}, -32600, "Invalid request")
	}
	v, _ := msg.Get("method")
	found := v.AsString()
	if found == nil {
		return relayRpcError(jsonx.Value{}, -32600, "Invalid request")
	}
	method := *found
	id, ok2 := msg.Get("id")
	if !ok2 {
		return jsonx.Value{}
	}
	if !id.IsNumber() && !id.IsString() {
		return relayRpcError(jsonx.Value{}, -32600, "Invalid request")
	}
	params, _ := msg.Get("params")
	v2, _ := params.Get("_meta")
	claimed := boardDisplay(v2, "io.modelcontextprotocol/protocolVersion", "")
	if !(claimed == "") && claimed != "2026-07-28" {
		return relayRpcError(id, -32022, "Unsupported protocol version: "+claimed)
	}
	modern := claimed == "2026-07-28" || method == "server/discover"
	if method == "server/discover" {
		return relayRpcResult(id, true, relayInitialize(params, true))
	}
	if method == "initialize" {
		return relayRpcResult(id, false, relayInitialize(params, false))
	}
	if !modern && method == "ping" {
		return relayRpcResult(id, false, cockpitObject([]rt.Tuple2[string, jsonx.Value]{}))
	}
	if method == "tools/list" {
		return relayRpcResult(id, modern, relayTools(modern))
	}
	if method == "tools/call" {
		return relayCallFrame(id, modern, params)
	}
	return relayRpcError(id, -32601, "Method not found: "+method)
}

func relayReply(frame, result jsonx.Value, errorValue string) jsonx.Value {
	var text string
	if errorValue == "" {
		text = result.Encode()
	} else {
		text = errorValue
	}
	content := tourRows([]jsonx.Value{cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "type", B: cockpitStr("text")}, rt.Tuple2[string, jsonx.Value]{A: "text", B: cockpitStr(text)}})})
	body := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "content", B: content}, rt.Tuple2[string, jsonx.Value]{A: "isError", B: jsonx.Bool(!(errorValue == ""))}})
	v, _ := frame.Get("id")
	return relayRpcResult(v, mcpBool(frame, "modern"), body)
}
