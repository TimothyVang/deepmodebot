package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func ompError(id string, code int32, message, data string) string {
	if data == "" {
		return rpcError(id, code, message)
	}
	return `{"error":{"code":` + strconv.Itoa(int(code)) + ",\"data\":" + data + ",\"message\":" + jsonx.Encode(message) + "},\"id\":" + id + `,"jsonrpc":"2.0"}`
}

func ompSuccess(id, body string, modern bool) string {
	if !modern {
		return rpcSuccess(id, body)
	}
	out := `{"_meta":{"io.modelcontextprotocol/serverInfo":` + ompServerInfo() + `},"resultType":"result"`
	if len(body) > 2 {
		out += ","
		out += body[1 : len(body)-1]
	}
	out += "}"
	return rpcSuccess(id, out)
}

func ompResource(h *Host, id string, params jsonx.Value, modern bool) string {
	uri := rt.Trim(streamString(params, []string{"uri"}))
	if uri == "" {
		return rpcError(id, -32602, "Invalid params: `uri` is required.")
	}
	cwd := rt.Trim(streamString(params, []string{"cwd"}))
	var v string
	if cwd == "" {
		v = ""
	} else {
		v = ompResolvePath(h, cwd)
	}
	item := resolveSkillUri(h, uri, v)
	if !(item.Error == "") {
		var code int32
		if strings.Contains(item.Error, "not found") || strings.Contains(item.Error, "does not exist") {
			code = -32002
		} else {
			code = -32602
		}
		var data string
		if item.AvailableSkills != nil {
			data = "{\"availableSkills\":" + jsonx.Encode(*item.AvailableSkills) + "}"
		} else {
			data = ""
		}
		return ompError(id, code, item.Error, data)
	}
	lower := rt.AsciiLower(item.Uri)
	var mime string
	if strings.HasSuffix(lower, ".md") {
		mime = "text/markdown"
	} else if strings.HasSuffix(lower, ".json") {
		mime = "application/json"
	} else {
		mime = "text/plain"
	}
	body := item.Content
	if item.Entries != nil {
		mime = "application/json"
		body = prettyJSON("{\"entries\":" + jsonx.Encode(*item.Entries) + ",\"resolvedPath\":" + jsonx.Encode(item.ResolvedPath) + ",\"source\":" + jsonx.Encode(item.Source) + ",\"uri\":" + jsonx.Encode(item.Uri) + "}")
	}
	return ompSuccess(id, `{"contents":[{"mimeType":"`+mime+`","text":`+jsonx.Encode(body)+",\"uri\":"+jsonx.Encode(item.Uri)+"}]}", modern)
}

func ompReply(h *Host, raw string) *string {
	req, err := jsonx.Parse(raw)
	if err != nil {
		return new(rpcError("null", -32700, "Parse error"))
	}
	if !req.IsObject() {
		return new(rpcError("null", -32600, "Invalid Request: expected JSON object"))
	}
	key, ok := req.Get("id")
	if !ok {
		return nil
	}
	id := orderedJSON(key)
	v, _ := req.Get("method")
	found := v.AsString()
	if found == nil {
		return new(rpcError(id, -32600, "Invalid Request: missing method"))
	}
	method := *found
	params, _ := req.Get("params")
	meta, _ := params.Get("_meta")
	v2, _ := meta.Get("io.modelcontextprotocol/protocolVersion")
	claimed := v2.AsString()
	versions := jsonx.Encode(ompSupportedProtocols)
	if claimed != nil && !slices.Contains(ompModernProtocols, *claimed) {
		return new(ompError(id, -32022, "Unsupported protocol version: "+*claimed, "{\"supportedProtocolVersions\":"+versions+"}"))
	}
	modern := claimed != nil
	var body string
	switch method {
	case "initialize", "server/discover":
		discover := method == "server/discover"
		requested := streamString(params, []string{"protocolVersion"})
		var version string
		if discover {
			version = ompModernProtocols[0]
		} else if slices.Contains(ompSupportedProtocols, requested) {
			version = requested
		} else {
			version = ompLegacyProtocols[0]
		}
		var extra string
		if discover {
			extra = ",\"supportedProtocolVersions\":" + versions
		} else {
			extra = ""
		}
		result := `{"capabilities":{"tools":{}},"instructions":` + jsonx.Encode(ompServerInstructions) + `,"protocolVersion":"` + version + `","serverInfo":` + ompServerInfo() + extra + "}"
		return new(ompSuccess(id, result, discover))
	case "ping":
		body = "{}"
	case "resources/list":
		body = "{\"resources\":[]}"
	case "resources/read":
		return new(ompResource(h, id, params, modern))
	case "prompts/list":
		body = "{\"prompts\":[]}"
	case "tools/list":
		var extra2 string
		if modern {
			extra2 = `,"ttlMs":300000,"cacheScope":"global"`
		} else {
			extra2 = ""
		}
		body = "{\"tools\":" + ompToolsSchema() + extra2 + "}"
	case "tools/call":
		name := streamString(params, []string{"name"})
		args, _ := params.Get("arguments")
		switch name {
		case "omp_run", "omp_task":
			body = ompRunTool(h, args, name == "omp_task")
		case "omp_resolve":
			body = orderedJSON(handleOmpResolve(h, args))
		default:
			return new(rpcError(id, -32602, "Unknown tool: "+name))
		}
	default:
		return new(rpcError(id, -32601, "Method not found: "+method))
	}
	return new(ompSuccess(id, body, modern))
}

func ompStdio(h *Host) error {
	reader := FrameReader{Chunk: []byte(nil)}
	for {
		v, err := nextOmpFrame(h, &reader)
		if err != nil {
			return err
		}
		if v == nil {
			break
		}
		if !(v.Error == "") {
			if err := sendFrame(h, rpcError("null", -32600, v.Error), v.Headers); err != nil {
				return err
			}
			if v.Fatal {
				break
			}
		} else if found := ompReply(h, v.Raw); found != nil {
			if err := sendFrame(h, *found, v.Headers); err != nil {
				return err
			}
		}
	}
	return nil
}
