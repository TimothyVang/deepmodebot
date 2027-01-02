package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func directSpecs() []jsonx.Value {
	data, err := jsonx.Parse(`{"tools":[{"name":"read_file","description":"Read a text file inside the workspace.","parameters":{"type":"object","required":["path"],"properties":{"path":{"type":"string","description":"Workspace-relative or absolute path"},"start_line":{"type":"integer"},"end_line":{"type":"integer"}}}},{"name":"write_file","description":"Create or overwrite a file inside the workspace.","parameters":{"type":"object","required":["path","content"],"properties":{"path":{"type":"string"},"content":{"type":"string"}}}},{"name":"edit_file","description":"Replace an exact target string in an existing workspace file.","parameters":{"type":"object","required":["path","target","replacement"],"properties":{"path":{"type":"string"},"target":{"type":"string"},"replacement":{"type":"string"}}}},{"name":"glob","description":"List files in the workspace matching a substring or extension pattern.","parameters":{"type":"object","properties":{"pattern":{"type":"string"}}}},{"name":"grep","description":"Search text files in the workspace for a literal substring.","parameters":{"type":"object","required":["query"],"properties":{"query":{"type":"string"}}}},{"name":"execute","description":"Run a shell command inside the workspace and return exit code and output.","parameters":{"type":"object","required":["command"],"properties":{"command":{"type":"string"}}}}]}`)
	if err != nil {
		data = jsonx.Value{}
	}
	return rulesRows(data, "tools")
}

func directServers(h *Host, tools *[]jsonx.Value) rt.Map[string, BridgeServer] {
	var enabled rt.Map[string, BridgeServer]
	requested := rt.Or(h.Env.Var("DMB_DIRECT_MCP_SERVERS"), "")
	if rt.Trim(requested) == "" {
		return enabled
	}
	configs := bridgeDiscover(h, homeDir(h))
	for _, name := range rt.Split(requested, ",") {
		server, ok := configs.GetClone(rt.Trim(name))
		if !ok {
			continue
		}
		list, err := bridgeCall(h, server, "tools/list", cockpitObject([]rt.Tuple2[string, jsonx.Value]{}))
		if err != nil {
			continue
		}
		for _, item := range rulesRows(list, "tools") {
			short := streamString(item, []string{"name"})
			if short == "" {
				continue
			}
			full := "mcp__" + server.Name + "__" + short
			schema, ok2 := item.Get("inputSchema")
			if !ok2 {
				schema = cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "type", B: cockpitStr("object")}, rt.Tuple2[string, jsonx.Value]{A: "properties", B: cockpitObject([]rt.Tuple2[string, jsonx.Value]{})}})
			}
			*tools = append(*tools, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "name", B: cockpitStr(full)}, rt.Tuple2[string, jsonx.Value]{A: "description", B: cockpitStr(streamString(item, []string{"description"}))}, rt.Tuple2[string, jsonx.Value]{A: "parameters", B: schema}}))
			enabled.Insert(full, rt.Clone(server))
		}
	}
	return enabled
}

func directBlock(h *Host, root string, call DirectCall) string {
	for _, key := range []string{"command", "cmd", "CommandLine", "cmdline"} {
		v, _ := call.Arguments.Get(key)
		found := v.AsString()
		if found == nil {
			continue
		}
		command := *found
		reasons := checkCommand(command, fenceRules())
		if !(len(reasons) == 0) {
			return strings.Join(reasons, "; ")
		}
	}
	if isMutatingTool(call.Name) {
		for _, key2 := range []string{"path", "file_path", "Path", "TargetFile", "target_file"} {
			v, _ := call.Arguments.Get(key2)
			found := v.AsString()
			if found == nil {
				continue
			}
			path := *found
			reasons, err := checkPath(h, path, root)
			if err != nil {
				return "cannot resolve tool path"
			}
			if !(len(reasons) == 0) {
				return strings.Join(reasons, "; ")
			}
		}
	}
	return ""
}

func directTool(h *Host, root string, call DirectCall, servers rt.Map[string, BridgeServer], deadline int) (string, *int32) {
	reason := directBlock(h, root, call)
	if !(reason == "") {
		return "BLOCKED by Deepmode guard: " + reason, nil
	}
	if strings.HasPrefix(call.Name, "mcp__") {
		cfg, ok := servers.GetClone(call.Name)
		if !ok {
			return "ERROR: unknown tool " + call.Name, nil
		}
		prefixValue := "mcp__" + cfg.Name + "__"
		name, ok2 := strings.CutPrefix(call.Name, prefixValue)
		if !ok2 {
			return "ERROR: invalid tool name", nil
		}
		params := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "name", B: cockpitStr(name)}, rt.Tuple2[string, jsonx.Value]{A: "arguments", B: call.Arguments}})
		reply, err := bridgeCall(h, cfg, "tools/call", params)
		if err != nil {
			failure := err.(DbError)
			return "ERROR: " + failure.Message, nil
		}
		return prettyJSON(orderedJSON(reply)), nil
	}
	if call.Name == "execute" {
		command := streamString(call.Arguments, []string{"command"})
		cmd := boardShell(h, root, command)
		var env []string
		for _, pair := range childEnv(h) {
			key := rt.SplitN(pair, "=", 2)[0]
			if !childScrub(key, true) && !slices.Contains(providerEnvNames(), key) {
				env = append(env, pair)
			}
		}
		cmd.Env = new(env)
		seconds := float64(min(leftNs(h, deadline), 90000000000)) / 1000000000.0
		exit, output := loopLimited(h, cmd, seconds)
		if exit == nil {
			return "ERROR: command timed out\n[Command finished with exit code 124]", new(int32(124))
		}
		code := *exit
		return output + "\n[Command finished with exit code " + strconv.Itoa(int(code)) + "]", new(code)
	}
	text, err := directWorkspace(h, root, call.Name, call.Arguments)
	if err != nil {
		failure := err.(DbError)
		return "ERROR: " + failure.Message, nil
	}
	return text, nil
}

func directEmit(h *Host, out *ChildResult, event *StreamEvent, stream bool) {
	event.Timestamp = liveStamp(h)
	if out.Sse {
		httpEvent(h, "updates", httpUpdateData(*event))
	} else if stream {
		showUpdate(h, *event)
	}
	out.Events = append(out.Events, *event)
}

func directTurn(role, text string, calls []DirectCall) jsonx.Value {
	obj := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "role", B: cockpitStr(role)}, rt.Tuple2[string, jsonx.Value]{A: "content", B: cockpitStr(text)}})
	if len(calls) == 0 {
		return obj
	}
	var parts []jsonx.Value
	for _, call := range calls {
		f := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "name", B: cockpitStr(call.Name)}, rt.Tuple2[string, jsonx.Value]{A: "arguments", B: cockpitStr(orderedJSON(call.Arguments))}})
		parts = append(parts, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "type", B: cockpitStr("function")}, rt.Tuple2[string, jsonx.Value]{A: "id", B: cockpitStr(call.ID)}, rt.Tuple2[string, jsonx.Value]{A: "function", B: f}}))
	}
	return tourPut(obj, "tool_calls", tourRows(parts))
}

func directCheckRun(req ChildRequest) error {
	if req.DB != 0 && !(req.RunID == "") {
		v, err := activeRuns(req.DB, req.Thread)
		if err != nil {
			return err
		}
		if !slices.Contains(v, req.RunID) {
			return DbError{Message: "run cancelled"}
		}
	}
	return nil
}

func directRun(h *Host, req ChildRequest, cfg StudioConfig, watches []*sys.Watcher) (ChildResult, error) {
	start := h.Clock.Now()
	var ms int
	if req.TimeoutMs == 0 || req.TimeoutMs > 1200000 {
		ms = 1200000
	} else {
		ms = req.TimeoutMs
	}
	deadline := start + ms*1000000
	ep, err := pvEndpoint(h, req.DB, cfg, req.Model)
	if err != nil {
		return ChildResult{}, err
	}
	out := ChildResult{Harness: "direct", Provider: ep.ID, Model: ep.Model, Sse: req.Sse}
	var system string
	if req.SystemPrompt == "" {
		system = "You are a Deepmode coding agent running inside an isolated workspace. Use tools when inspecting or editing files or running tests; answer directly for pure questions."
	} else {
		system = req.SystemPrompt
	}
	history := []jsonx.Value{directTurn("system", system, []DirectCall{}), directTurn("user", req.Prompt, []DirectCall{})}
	tools := directSpecs()
	servers := directServers(h, &tools)
	timeout := DbError{Message: "harness timed out after " + strconv.Itoa(ms) + "ms"}
	out.FinalText = "Agent loop reached max_steps (12)."
	for range 12 {
		if leftNs(h, deadline) < 1000000 {
			return ChildResult{}, timeout
		}
		if err := directCheckRun(req); err != nil {
			return ChildResult{}, err
		}
		if err := runInterrupted(h, watches, req.RunID); err != nil {
			return ChildResult{}, err
		}
		payload := directPayload(ep.Kind, ep.Model, system, history, tools)
		reply, err := pvPost(h, ep, payload, min(120000, leftNs(h, deadline)/1000000))
		if err != nil {
			return ChildResult{}, err
		}
		if err := runInterrupted(h, watches, req.RunID); err != nil {
			return ChildResult{}, err
		}
		step := directStep(ep.Kind, reply)
		out.PromptTokens = pvTotal(out.PromptTokens, step.Input)
		out.CompletionTokens = pvTotal(out.CompletionTokens, step.Output)
		out.TotalTokens = pvTotal(out.PromptTokens, out.CompletionTokens)
		if step.Input > 0 || step.Output > 0 {
			usage := StreamEvent{Kind: "usage", TokensIn: step.Input, TokensOut: step.Output, ToolInput: jsonx.Value{}}
			directEmit(h, &out, &usage, req.Stream)
		}
		if !(step.Text == "") {
			event := StreamEvent{Kind: "text", Text: step.Text, ToolInput: jsonx.Value{}}
			directEmit(h, &out, &event, req.Stream)
		}
		if len(step.Calls) == 0 {
			out.FinalText = step.Text
			break
		}
		history = append(history, directTurn("assistant", step.Text, step.Calls))
		for _, call := range step.Calls {
			if leftNs(h, deadline) == 0 {
				return ChildResult{}, timeout
			}
			if err := runInterrupted(h, watches, req.RunID); err != nil {
				return ChildResult{}, err
			}
			if err := directCheckRun(req); err != nil {
				return ChildResult{}, err
			}
			event2 := StreamEvent{
				Kind:      "tool_call",
				ToolName:  call.Name,
				ToolInput: call.Arguments,
				Command:   streamString(call.Arguments, []string{"command"}),
				FilePath:  streamString(call.Arguments, []string{"path"}),
			}
			directEmit(h, &out, &event2, req.Stream)
			text, exit := directTool(h, req.WorkDir, call, servers, deadline)
			result := StreamEvent{Kind: "tool_result", ToolName: call.Name, Text: text, ExitCode: exit, ToolInput: jsonx.Value{}}
			directEmit(h, &out, &result, req.Stream)
			turn := tourPut(directTurn("tool", text, []DirectCall{}), "tool_call_id", cockpitStr(call.ID))
			history = append(history, tourPut(turn, "name", cockpitStr(call.Name)))
		}
	}
	out.DurationMs = int64((h.Clock.Now() - start) / 1000000)
	return out, nil
}
