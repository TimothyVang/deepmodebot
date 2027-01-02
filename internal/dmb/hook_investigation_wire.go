package dmb

import (
	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func investigationCall(mode, mark string, root, sid string, event jsonx.Value) InvestigationCall {
	tool := investigationFirst(event, []string{"tool_name", "toolName"})
	input, ok := event.Get("tool_input")
	if !ok {
		v, _ := event.Get("input")
		input = v
	}
	return InvestigationCall{
		Mark:   mark,
		Root:   root,
		Sid:    sid,
		Mode:   mode,
		Event:  event,
		Tool:   tool,
		Input:  input,
		Prompt: boardDisplay(event, "prompt", ""),
	}
}

func investigationMode(action string) string {
	switch action {
	case "activate", "before-agent-start":
		return "prompt"
	case "if-active", "enforce", "tool-call":
		return "before"
	case "post", "tool-result":
		return "after"
	case "stop", "session-stop":
		return "stop"
	default:
		return ""
	}
}

func claudeHook(h *Host, action, dir string, event jsonx.Value) *string {
	output := claudeHookChecked(h, action, dir, event)
	if action == "activate" {
		return learnClaude(h, output, event)
	}
	return output
}

func claudeHookChecked(h *Host, action, dir string, event jsonx.Value) *string {
	mode := investigationMode(action)
	sid := hookSanitizeID(boardDisplay(event, "session_id", ""))
	mark := claudeMarkPath(dir, sid)
	if mode == "stop" {
		output := claudeEvent(h, action, dir, event)
		if output != nil {
			return output
		}
	}
	reply := InvestigationReply{}
	if !(mode == "") && !(mark == "") {
		roots := hookResolveProjectRoots(h, claudeResolveCwd(h, event))
		reply = investigation(h, investigationCall(mode, mark, roots[0], sid, event))
	}
	if mode == "after" {
		if reply.Note == "" {
			return nil
		}
		return claudeContext(boardDisplay(event, "hook_event_name", "PostToolUse"), reply.Note)
	}
	if !(reply.Reason == "") {
		if mode == "stop" {
			return new(claudeStopOutput(reply.Reason))
		}
		return claudeDeny(reply.Reason)
	}
	if mode == "stop" {
		return nil
	}
	return claudeEvent(h, action, dir, event)
}

func codexHook(h *Host, given, dir string, event jsonx.Value) jsonx.Value {
	if !event.IsObject() {
		return codexAllow()
	}
	var action string
	if given == "auto" {
		action = codexAutoMode(event)
	} else {
		action = given
	}
	output := codexHookChecked(h, action, dir, event)
	if action == "activate" {
		return learnContext(h, output, "codex", event)
	}
	return output
}

func codexHookChecked(h *Host, action, dir string, event jsonx.Value) jsonx.Value {
	mode := investigationMode(action)
	if mode == "" {
		return codexEvent(h, action, dir, event)
	}
	if mode == "stop" {
		output := codexEvent(h, action, dir, event)
		if output.Encode() != codexAllow().Encode() {
			return output
		}
	}
	session := codexSession(h, event, dir)
	reply := investigation(h, investigationCall(mode, session.Mark, session.Roots[0], session.Sid, event))
	if mode == "after" {
		if reply.Note == "" {
			return codexAllow()
		}
		return codexContext("PostToolUse", []string{reply.Note})
	}
	if !(reply.Reason == "") {
		if mode != "stop" {
			return codexDeny(reply.Reason)
		}
		return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "decision", B: cockpitStr("block")}, rt.Tuple2[string, jsonx.Value]{A: "reason", B: cockpitStr(reply.Reason)}})
	}
	if mode == "stop" {
		return codexAllow()
	}
	return codexEvent(h, action, dir, event)
}

func agyHook(h *Host, event jsonx.Value, enforce bool) jsonx.Value {
	if !event.IsObject() {
		return cockpitObject([]rt.Tuple2[string, jsonx.Value]{})
	}
	hook := boardDisplay(event, "hookEventName", "")
	tool, _ := event.Get("toolCall")
	var mode string
	switch hook {
	case "Stop":
		mode = "stop"
	case "PostToolUse":
		mode = "after"
	case "PreToolUse":
		mode = "before"
	default:
		if hook == "" && !tool.IsNull() {
			mode = "before"
		} else {
			mode = "prompt"
		}
	}
	if mode == "stop" {
		output := agyEvent(h, event, enforce)
		end := boardDisplay(event, "terminationReason", "")
		if output.Encode() != cockpitObject([]rt.Tuple2[string, jsonx.Value]{}).Encode() || !(end == "") && end != "NO_TOOL_CALL" {
			return output
		}
	}
	session := agySession(h, event)
	call := investigationCall(mode, session.Mark, session.Roots[0], session.Sid, event)
	if mode == "prompt" {
		call.Prompt = agyFirst(event, []string{"lastUserInput", "prompt"}, "")
	}
	if mode == "before" || mode == "after" {
		parsed := agyCall(h, tool, session.Cwd)
		call.Tool = parsed.Name
		call.Input = parsed.Args
	}
	reply := investigation(h, call)
	if mode == "after" {
		return cockpitObject([]rt.Tuple2[string, jsonx.Value]{})
	}
	if !(reply.Reason == "") {
		if mode != "stop" {
			return agyDeny(reply.Reason)
		}
		return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "decision", B: cockpitStr("continue")}, rt.Tuple2[string, jsonx.Value]{A: "reason", B: cockpitStr(reply.Reason)}})
	}
	if mode == "stop" {
		return cockpitObject([]rt.Tuple2[string, jsonx.Value]{})
	}
	return agyEvent(h, event, enforce)
}

func ompHook(h *Host, kind string, payload jsonx.Value) jsonx.Value {
	action := rt.Replace(kind, "_", "-")
	if action == "before-agent-start" {
		return learnOmp(h, ompHookChecked(h, kind, action, payload), hookOmpEvent(h, payload))
	}
	return ompHookChecked(h, kind, action, payload)
}

func ompHookChecked(h *Host, kind, action string, payload jsonx.Value) jsonx.Value {
	mode := investigationMode(action)
	if mode == "" {
		return hookHandleOmpEvent(h, kind, payload)
	}
	e := hookOmpEvent(h, payload)
	if e.Sub || e.Sid == "" {
		if mode == "after" {
			return cockpitObject([]rt.Tuple2[string, jsonx.Value]{})
		}
		return hookHandleOmpEvent(h, kind, payload)
	}
	if mode == "stop" {
		output := hookHandleOmpEvent(h, kind, payload)
		if boardDisplay(output, "decision", "") == "block" {
			return output
		}
	}
	roots := hookResolveProjectRoots(h, e.Cwd)
	reply := investigation(h, investigationCall(mode, hookOmpSessionPath(h, e.Sid), roots[0], e.Sid, e.Ev))
	if mode == "after" {
		if reply.Note == "" {
			return cockpitObject([]rt.Tuple2[string, jsonx.Value]{})
		}
		return hookOmpNote(new(reply.Note))
	}
	if mode == "stop" {
		if reply.Reason == "" {
			return cockpitObject([]rt.Tuple2[string, jsonx.Value]{})
		}
		return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "decision", B: cockpitStr("block")}, rt.Tuple2[string, jsonx.Value]{A: "reason", B: cockpitStr(reply.Reason)}})
	}
	if !(reply.Reason == "") {
		return hookOmpBlock(reply.Reason)
	}
	result := hookHandleOmpEvent(h, kind, payload)
	if mode != "prompt" || !reply.Active {
		return result
	}
	var fields rt.Map[string, jsonx.Value]
	for _, key := range []string{"message", "specStatus"} {
		if found := result.Lookup(key); found != nil {
			fields.Insert(key, *found)
		}
	}
	fields.Insert("investigation", jsonx.Bool(true))
	return rulesObj(fields)
}
