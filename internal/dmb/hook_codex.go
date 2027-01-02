package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

var codexHookModes []string = []string{"auto", "session-start", "session-notice", "activate", "if-active", "enforce", "post", "stop"}

type HookSessionMark struct {
	Active         bool            `json:"active"`
	SpecEnforced   bool            `json:"spec_enforced"`
	SpecInjected   bool            `json:"spec_injected"`
	ResumeInjected bool            `json:"resume_injected"`
	EditedRepo     bool            `json:"edited_repo"`
	Thrash         HookThrashState `json:"thrash"`
	Gates          HookTargetGates `json:"gates"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *HookSessionMark) SetDefaults() {
	v.Thrash = HookThrashState{}
	v.Gates = HookTargetGates{}
}

type HookCodexSession struct {
	Cwd   string
	Roots []string
	Sid   string
	Mark  string
}

func codexAllow() jsonx.Value {
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{})
}

func codexDeny(reason string) jsonx.Value {
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "hookSpecificOutput", B: cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "hookEventName", B: cockpitStr("PreToolUse")}, rt.Tuple2[string, jsonx.Value]{A: "permissionDecision", B: cockpitStr("deny")}, rt.Tuple2[string, jsonx.Value]{A: "permissionDecisionReason", B: cockpitStr(reason)}})}})
}

func codexContext(event string, parts []string) jsonx.Value {
	if len(parts) == 0 {
		return codexAllow()
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "hookSpecificOutput", B: cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "hookEventName", B: cockpitStr(event)}, rt.Tuple2[string, jsonx.Value]{A: "additionalContext", B: cockpitStr(strings.Join(parts, "\n\n"))}})}})
}

func codexMarkPath(h *Host, dir, sid string) string {
	if sid == "" {
		return ""
	}
	root := expandHome(h, rt.Trim(dir))
	if root == "" {
		home := rt.Trim(rt.Or(h.Env.Var("CODEX_HOME"), ""))
		var base string
		if home == "" {
			base = nativeJoin(homeDir(h), ".codex")
		} else {
			base = expandHome(h, home)
		}
		root = nativeJoin(base, "deepmodebot-guard")
	}
	return nativeJoin(nativeJoin(root, "active-sessions"), sid)
}

func codexSession(h *Host, event jsonx.Value, dir string) HookCodexSession {
	raw, ok := event.Get("session_id")
	if !ok {
		v, _ := event.Get("sessionId")
		raw = v
	}
	sid := hookSanitizeID(rt.Or(raw.AsString(), ""))
	v, err := h.Fs.Resolve(".")
	if err != nil {
		v = "."
	}
	cwd := expandHome(h, hookCwd(event, v, "cwd"))
	roots := hookResolveProjectRoots(h, cwd)
	mark := codexMarkPath(h, dir, sid)
	return HookCodexSession{Cwd: cwd, Roots: roots, Sid: sid, Mark: mark}
}

func codexReadMark(h *Host, mark string) *HookSessionMark {
	if mark == "" || cqSymlink(h, mark) {
		return nil
	}
	raw, err := h.Fs.ReadText(mark)
	if err != nil {
		return nil
	}
	val, err := jsonx.Parse(rt.Trim(raw))
	if err != nil {
		val = jsonx.Value{}
	}
	state, err := jsonx.Decode[HookSessionMark](rt.Trim(raw))
	if err != nil {
		state = HookSessionMark{Thrash: HookThrashState{}, Gates: HookTargetGates{}}
	}
	// Older versions represented active sessions with empty marker files.
	v, _ := val.Get("active")
	if !v.IsBool() {
		state.Active = true
	}
	return new(state)
}

func hookWriteMark(h *Host, mark string, state HookSessionMark, prune bool) {
	if mark == "" {
		return
	}
	dir, err := rt.ParentPathIn(rt.HostFlavor(), mark)
	if err != nil {
		return
	}
	if cqSymlink(h, dir) || cqSymlink(h, mark) {
		return
	}
	if err := h.Fs.MakeDirAll(dir); err != nil {
		return
	}
	if prune {
		hookPruneOldFiles(h, dir, hookMarkMaxAgeSecs)
	}
	_ = h.Fs.WriteAtomic(mark, []byte(jsonx.Encode(state)))
}

func codexActivated(prompt string) bool {
	return findRule(compileRule(`(?:^|\s)\$deepmodebot(?::[\w-]+)?\b|^\s*/(?:deepmodebot:|(?:deep|deepmodebot)\b)`), prompt, 0) != nil
}

func codexReadOnly(prompt string) bool {
	return findRule(compileRule("(?i)(?:^|\\s)[$/]deepmodebot:(?:review-pr|pr-thread)\\b"), prompt, 0) != nil
}

func codexActivate(h *Host, session HookCodexSession, prompt string) jsonx.Value {
	if session.Mark == "" {
		return codexAllow()
	}
	root := session.Roots[0]
	mode := hookSpecRubricMode(h, root)
	readOnly := codexReadOnly(prompt)
	quiet := hookQuietContext(readOnly, mode, prompt)
	activated := codexActivated(prompt)
	found := codexReadMark(h, session.Mark)
	if found == nil {
		found = new(HookSessionMark{Thrash: HookThrashState{}, Gates: HookTargetGates{}})
	}
	state := *found
	inactive := !activated && mode != HookSpecModeAlways && !state.Active
	var parts []string
	if !quiet && mode != HookSpecModeOff && !state.ResumeInjected {
		if found2 := hookUnfinishedBoardResumeMessage(h, root, session.Sid); found2 != nil {
			parts = append(parts, *found2)
			state.ResumeInjected = true
		}
	}
	if inactive && len(parts) == 0 {
		return codexAllow()
	}
	if !inactive {
		state.Active = activated || state.Active
		enforced := mode != HookSpecModeOff && !readOnly
		state.SpecEnforced = enforced || state.SpecEnforced
		state.Thrash = HookThrashState{}
		if !quiet && enforced && !state.SpecInjected {
			parts = append(parts, hookSpecRubricDirective(session.Sid, HookHarnessKindCodex))
			state.SpecInjected = true
		}
		if !quiet && activated && cqEnabled(h, root) {
			parts = append(parts, hookCodeQualityDirective())
		}
	}
	hookWriteMark(h, session.Mark, state, true)
	return codexContext("UserPromptSubmit", parts)
}

func codexStart(h *Host, session HookCodexSession) jsonx.Value {
	var parts []string
	if found := rulesWatchNotice(h, session.Cwd, "codex"); found != nil {
		parts = append(parts, *found)
	}
	root := session.Roots[0]
	if hookSpecRubricMode(h, root) != HookSpecModeOff {
		if found2 := hookUnfinishedBoardResumeMessage(h, root, session.Sid); found2 != nil {
			parts = append(parts, *found2)
		}
	}
	return codexContext("SessionStart", parts)
}

func codexStop(h *Host, session HookCodexSession) jsonx.Value {
	found := codexReadMark(h, session.Mark)
	if found == nil {
		found = new(HookSessionMark{Thrash: HookThrashState{}, Gates: HookTargetGates{}})
	}
	state := *found
	verdict := hookTargetStopRecovering(h, &state.Gates, session.Roots[0], session.Sid)
	hookWriteMark(h, session.Mark, state, false)
	if verdict == nil {
		return codexAllow()
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "decision", B: cockpitStr("block")}, rt.Tuple2[string, jsonx.Value]{A: "reason", B: cockpitStr(*verdict)}})
}

func codexAutoMode(event jsonx.Value) string {
	name, ok := event.Get("hook_event_name")
	if !ok {
		v, _ := event.Get("hookEventName")
		name = v
	}
	subject := rt.Or(name.AsString(), "")
	switch subject {
	case "SessionStart":
		return "session-start"
	case "UserPromptSubmit":
		return "activate"
	case "PreToolUse":
		return "if-active"
	case "PostToolUse", "PostToolUseFailure":
		return "post"
	case "Stop":
		return "stop"
	default:
		return ""
	}
}

func codexArgs(args []string) (string, string) {
	if len(args) == 0 {
		return "auto", ""
	}
	if len(args) <= 2 && args[len(args)-1] == "--data-dir" {
		return "", ""
	}
	if args[0] == "--data-dir" {
		return "auto", args[1]
	}
	if len(args) > 2 && args[1] == "--data-dir" {
		return args[0], args[2]
	}
	v2 := args[0]
	v, _ := rt.At(args, 1)
	return v2, v
}

func codexEvent(h *Host, mode, dir string, event jsonx.Value) jsonx.Value {
	if !event.IsObject() {
		return codexAllow()
	}
	var action string
	if mode == "auto" {
		action = codexAutoMode(event)
	} else {
		action = mode
	}
	if action == "" {
		return codexAllow()
	}
	session := codexSession(h, event, dir)
	switch action {
	case "session-start", "session-notice":
		return codexStart(h, session)
	case "activate":
		return codexActivate(h, session, rt.Or(hookString(event, "prompt"), ""))
	case "stop":
		return codexStop(h, session)
	case "if-active", "enforce":
		return codexTool(h, session, event, action == "enforce")
	default:
		return codexAllow()
	}
}

func hookCodexCLI(h *Host, args []string, raw string) (byte, error) {
	mode, dir := codexArgs(args)
	if !slices.Contains(codexHookModes, mode) {
		h.Stdio.Eprintln("usage: dmb hook codex [auto | session-start | activate | if-active | enforce | post | stop] [data-dir | --data-dir <dir>]")
		return 1, nil
	}
	event, err := jsonx.Parse(raw)
	if err != nil {
		h.Stdio.Eprintln("deepmodebot codex guard: unreadable hook input; not blocking")
		if err := h.Stdio.Write([]byte("{}\n")); err != nil {
			return 0, err
		}
		return 0, nil
	}
	out := codexHook(h, mode, dir, event)
	if err := h.Stdio.Write([]byte(simJSON(out) + "\n")); err != nil {
		return 0, err
	}
	return 0, nil
}
