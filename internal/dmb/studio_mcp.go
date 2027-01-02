package dmb

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func studioTools() string {
	entries := []string{`{"description":"Create a durable Deepmode Studio thread with optional isolated git worktree sandbox.","inputSchema":{"properties":{"harness":{"description":"auto|agy|claude|codex|omp|direct","type":"string"},"model":{"type":"string"},"repo_root":{"type":"string"},"sandbox_tier":{"description":"worktree|docker|none","type":"string"}},"type":"object"},"name":"thread_create"}`, `{"description":"Run a guarded turn on a durable thread using user subscription CLIs or omp OAuth/Maven providers.","inputSchema":{"properties":{"force_code_gates":{"type":"boolean"},"harness":{"type":"string"},"model":{"type":"string"},"prompt":{"type":"string"},"thread_id":{"type":"string"}},"required":["thread_id","prompt"],"type":"object"},"name":"thread_run"}`, `{"description":"Time-travel fork an existing thread (optionally switching harness or model).","inputSchema":{"properties":{"checkpoint_id":{"type":"string"},"harness":{"type":"string"},"model":{"type":"string"},"thread_id":{"type":"string"}},"required":["thread_id"],"type":"object"},"name":"thread_fork"}`, `{"description":"Query local LangSmith/Deepmode Studio traces with optional FTS5 full-text search.","inputSchema":{"properties":{"harness":{"type":"string"},"limit":{"type":"integer"},"query":{"type":"string"},"thread_id":{"type":"string"}},"type":"object"},"name":"trace_query"}`, `{"description":"List connected omp OAuth, custom models.yml (Maven/Spark/Qwen), and local Deepmode Studio providers (secrets redacted).","inputSchema":{"properties":{"connected_only":{"type":"boolean"}},"type":"object"},"name":"providers_list"}`, `{"description":"Run a shell command inside a named local Deepmode sandbox.","inputSchema":{"properties":{"command":{"type":"string"},"name":{"type":"string"}},"required":["name","command"],"type":"object"},"name":"sandbox_exec"}`}
	return "{\"tools\":[" + strings.Join(entries, ",") + "]}"
}

func rpcError(id string, code int32, message string) string {
	return `{"error":{"code":` + strconv.Itoa(int(code)) + ",\"message\":" + jsonx.Encode(message) + "},\"id\":" + id + `,"jsonrpc":"2.0"}`
}

func rpcSuccess(id, result string) string {
	return "{\"id\":" + id + `,"jsonrpc":"2.0","result":` + result + "}"
}

func mcpReply(h *Host, server *StudioMcp, raw string) *string {
	req, err := jsonx.Parse(raw)
	if err != nil {
		return new(rpcError("null", -32700, "Parse error: invalid JSON"))
	}
	if !req.IsObject() {
		return new(rpcError("null", -32700, "Parse error: expected request object"))
	}
	id, ok := req.Get("id")
	if !ok {
		return nil
	}
	if id.IsNull() {
		return nil
	}
	return mcpDispatch(h, server, req, id)
}

func mcpDispatch(h *Host, server *StudioMcp, req, id jsonx.Value) *string {
	key := orderedJSON(id)
	method := streamString(req, []string{"method"})
	var payload string
	switch method {
	case "initialize":
		payload = `{"capabilities":{"tools":{}},"protocolVersion":"2025-11-25","serverInfo":{"name":"deepmodebot-studio","version":"` + dmbVersion + "\"}}"
	case "ping":
		payload = "{}"
	case "tools/list":
		payload = studioTools()
	case "tools/call":
		params, _ := req.Get("params")
		name := streamString(params, []string{"name"})
		if name == "" {
			return new(rpcError(key, -32602, "missing tool name"))
		}
		args, _ := params.Get("arguments")
		json, err := studioTool(h, server, name, args)
		if err != nil {
			failure := err.(DbError)
			failure2 := `{"content":[{"text":` + jsonx.Encode(failure.Message) + `,"type":"text"}],"isError":true}`
			return new(rpcSuccess(key, failure2))
		}
		var ordered string
		if result := rt.Try(jsonx.Parse(json)); result.Err == nil {
			ordered = orderedJSON(result.Value)
		} else {
			ordered = json
		}
		text := prettyJSON(ordered)
		payload = `{"content":[{"text":` + jsonx.Encode(text) + `,"type":"text"}]}`
	default:
		return new(rpcError(key, -32601, "method not found: "+method))
	}
	return new(rpcSuccess(key, payload))
}

func studioStdio(h *Host, repo string) error {
	server := StudioMcp{Cfg: studioConfig(h, repo), Logins: PvLogins{}, WebhookReplay: HttpWebhookReplay{}}
	defer func() {
		if server.DB != 0 {
			SqliteClose(server.DB)
		}
	}()
	reader := FrameReader{Chunk: []byte(nil)}
	for {
		frame, err := nextFrame(h, &reader)
		if err != nil {
			failure := err.(DbError)
			return DbError{Message: "stdio read: " + failure.Message}
		}
		if frame == nil {
			break
		}
		if found := mcpReply(h, &server, frame.Raw); found != nil {
			if err := sendFrame(h, *found, frame.Headers); err != nil {
				failure := err.(DbError)
				return DbError{Message: "stdio write: " + failure.Message}
			}
		}
	}
	return nil
}

func studioMcpCLI(h *Host, args []string) (byte, error) {
	repo := ""
	i := 0
	for i < len(args) {
		arg := args[i]
		i++
		pair := rt.SplitN(arg, "=", 2)
		key := pair[0]
		if key == "--repo" || key == "-repo" || key == "--addr" || key == "-addr" {
			isRepo := strings.HasSuffix(key, "repo")
			var flag string
			if isRepo {
				flag = "--repo"
			} else {
				flag = "--addr"
			}
			var value string
			if len(pair) == 2 {
				value = pair[1]
			} else {
				next, ok := rt.At(args, i)
				if !ok {
					h.Stdio.Eprintln("dmb-studio serve: flag " + flag + " requires a value")
					return 1, nil
				}
				i++
				value = next
			}
			if isRepo {
				repo = value
			}
			continue
		}
		switch arg {
		case "--stdio", "-stdio", "--if-not-running", "-if-not-running", "--no-open", "-no-open":
		case "--help", "-h", "help":
			if err := h.Stdio.Write([]byte("Usage: dmb-studio serve --stdio [--repo DIR]\n")); err != nil {
				return 0, err
			}
			return 0, nil
		default:
			h.Stdio.Eprintln("dmb-studio serve: unknown flag \"" + arg + "\"")
			return 1, nil
		}
	}
	if err := studioStdio(h, repo); err != nil {
		failure := err.(DbError)
		h.Stdio.Eprintln("dmb-studio serve: " + failure.Message)
		return 1, nil
	}
	return 0, nil
}
