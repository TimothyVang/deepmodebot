package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

var codexPatchHeaders []string = []string{"*** Add File: ", "*** Update File: ", "*** Delete File: ", "*** Move to: "}

const codexUnparsedPatch string = "deepmodebot: apply_patch input had no parseable `*** Add File:`, `*** Update File:`, `*** Delete File:` or `*** Move to:` target; blocking fail-closed."

type CodexWrite struct {
	Targets []string
	Text    string
	Lines   int
}

type CodexCall struct {
	Session  HookCodexSession
	State    HookSessionMark
	Active   bool
	Enforced bool
	Worker   bool
}

func codexTexts(input jsonx.Value, key string) []string {
	if found := hookString(input, key); found != nil {
		return []string{*found}
	}
	return visualStrings(input, key)
}

func codexParseWrite(input jsonx.Value) CodexWrite {
	var chunks []string
	for _, key := range []string{"command", "patch", "input"} {
		for _, chunk := range codexTexts(input, key) {
			chunks = append(chunks, chunk)
		}
	}
	edit := CodexWrite{Text: strings.Join(chunks, "\n")}
	for _, line := range rt.Lines(edit.Text) {
		if strings.HasPrefix(line, "+") {
			edit.Lines++
		}
		trimmed := rt.Trim(line)
		for _, header := range codexPatchHeaders {
			if strings.HasPrefix(trimmed, header) {
				path := rt.Trim(trimmed[len(header):len(trimmed)])
				if !(path == "") && !slices.Contains(edit.Targets, path) {
					edit.Targets = append(edit.Targets, path)
				}
				break
			}
		}
	}
	file := rt.Trim(rt.Or(hookString(input, "file_path"), ""))
	if !(file == "") && !slices.Contains(edit.Targets, file) {
		edit.Targets = append(edit.Targets, file)
	}
	if rt.Trim(edit.Text) == "" {
		found := hookString(input, "content")
		if found == nil {
			found = new(rt.Or(hookString(input, "new_string"), ""))
		}
		edit.Text = *found
		for range rt.Lines(edit.Text) {
			edit.Lines++
		}
	}
	return edit
}

func codexRecord(h *Host, call CodexCall, edited bool, signal HookThrashSignal) jsonx.Value {
	if call.Session.Mark == "" || !(call.Active || call.Enforced) {
		return codexAllow()
	}
	state := rt.Clone(call.State)
	state.EditedRepo = state.EditedRepo || edited
	note := hookRecordThrashSignal(&state.Thrash, signal)
	hookWriteMark(h, call.Session.Mark, state, false)
	if note != nil {
		return codexContext("PreToolUse", []string{*note})
	}
	return codexAllow()
}

func codexShellReason(h *Host, call CodexCall, command string) *string {
	session := call.Session
	rule := hookRuleDenyReason(h, session.Cwd, []string{}, command)
	if rule != nil {
		return rule
	}
	if call.Active || call.Worker {
		if found := hookHoldoutCommandHit(h, command, session.Cwd, false); found != nil {
			return new(hookHoldoutReasonBackticked(*found))
		}
	}
	fence := hookSessionShellDenyReason(h, session.Cwd, call.State.Gates.Roots, new(command))
	if fence != nil {
		return fence
	}
	slice := hookWorkerSliceShellDenyReason(h, command)
	if slice != nil {
		return slice
	}
	if !(call.Active || call.Enforced) {
		return nil
	}
	if found := hookFindShellRewardHack(command); found != nil {
		return new("deepmodebot anti-reward-hacking guard blocked `" + *found + "`: " + hookRewardHackSuffixAgyClaude)
	}
	if !hookIsShipCommand(command) {
		return nil
	}
	return hookTargetShip(h, call.State.Gates, session.Roots[0], session.Sid, call.State.SpecEnforced || call.Enforced, call.State.EditedRepo, command)
}

func hookAbsolute(h *Host, target, cwd string) string {
	path := expandHome(h, target)
	var full string
	if rt.IsAbsolute(path) {
		full = path
	} else {
		full = nativeJoin(cwd, path)
	}
	return rt.NormalizePathIn(rt.HostFlavor(), full)
}

func codexWriteReason(h *Host, call CodexCall, target string, edit CodexWrite) *string {
	root := call.Session.Roots[0]
	abs := hookAbsolute(h, target, call.Session.Cwd)
	resolved := wsReal(h, abs)
	if call.Active || call.Worker {
		input := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "file_path", B: cockpitStr(target)}})
		if found := hookHoldoutToolHit(h, "Write", input, call.Session.Cwd); found != nil {
			return new(hookHoldoutReasonBackticked(*found))
		}
	} else if !call.Enforced {
		tamper := hookAntiTamperWriteDenyReason(h, target, abs, resolved)
		if tamper != nil {
			return tamper
		}
		return hookRustOnlyNoPythonDenyReason(h, root, resolved, target)
	}
	if call.Worker {
		slice := hookSliceDenyReason(h, root, abs)
		if slice != nil {
			return slice
		}
	}
	allowed := slices.Clone(call.Session.Roots)
	for _, extra := range hookExtraWriteRootsFor(h, call.Session.Roots) {
		allowed = append(allowed, extra)
	}
	if hookPathInsideAny(h, resolved, allowed) {
		contract := hookUIOrMotionContractDenyReason(h, root, resolved, target, edit.Lines, edit.Text)
		if contract != nil {
			return contract
		}
		python := hookRustOnlyNoPythonDenyReason(h, root, resolved, target)
		if python != nil {
			return python
		}
	} else if call.Active {
		return new(hookContainmentDenyReason(root, target))
	}
	return hookAntiTamperWriteDenyReason(h, target, abs, resolved)
}

func codexCapture(h *Host, call *CodexCall, targets []string) (bool, error) {
	edited := false
	for _, target := range targets {
		abs := hookAbsolute(h, target, call.Session.Cwd)
		found := hookTargetCapture(h, &call.State.Gates, wsReal(h, abs), call.Session.Roots)
		if found == nil {
			return false, DbError{Message: hookContainmentDenyReason(call.Session.Roots[0], target)}
		}
		root := *found
		if call.Worker || !hookIsNonScratchRepoWrite(h, root, abs) {
			continue
		}
		edited = true
		if call.Enforced {
			pre := hookSpecHookCheck(h, root, "pre-write", call.Session.Sid, false, true, abs)
			if pre.Block {
				var v string
				if pre.Reason == "" {
					v = "Spec-to-100 board required before editing"
				} else {
					v = pre.Reason
				}
				return false, DbError{Message: v}
			}
		}
	}
	return edited, nil
}

func codexWrite(h *Host, call CodexCall, tool string, input jsonx.Value) jsonx.Value {
	edit := codexParseWrite(input)
	if len(edit.Targets) == 0 {
		if tool == "apply_patch" && !(rt.Trim(edit.Text) == "") {
			return codexDeny(codexUnparsedPatch)
		}
		return codexAllow()
	}
	if found := hookRuleDenyReason(h, call.Session.Cwd, edit.Targets, ""); found != nil {
		return codexDeny(*found)
	}
	for _, target := range edit.Targets {
		if found2 := codexWriteReason(h, call, target, edit); found2 != nil {
			return codexDeny(*found2)
		}
	}
	if !(call.Active || call.Worker || call.Enforced) {
		return codexAllow()
	}
	next := rt.Clone(call)
	captured := rt.Try(codexCapture(h, &next, edit.Targets))
	hookWriteMark(h, next.Session.Mark, next.State, false)
	if captured.Err == nil {
		return codexRecord(h, next, captured.Value, HookThrashSignalEdit{hookAbsolute(h, edit.Targets[0], next.Session.Cwd)})
	}
	errValue := captured.Err.(DbError)
	return codexDeny(errValue.Message)
}

func codexTool(h *Host, session HookCodexSession, event jsonx.Value, enforce bool) jsonx.Value {
	input, _ := event.Get("tool_input")
	if !input.IsObject() {
		return codexAllow()
	}
	tool := rt.Or(hookString(event, "tool_name"), "")
	worker := !(rt.Or(h.Env.Var("DEEPMODEBOT_WORKER_ID"), "") == "")
	if tool == "spawn_agent" || tool == "Agent" {
		if (hookIsNestedEnv(h, false) || worker) && !hookAllowNestedSubagents(h, input.Encode()) {
			return codexDeny(hookAgyNestedReason)
		}
		return codexAllow()
	}
	mode := hookSpecRubricMode(h, session.Roots[0])
	saved := codexReadMark(h, session.Mark)
	fresh := saved == nil
	found := saved
	if found == nil {
		found = new(HookSessionMark{Thrash: HookThrashState{}, Gates: HookTargetGates{}})
	}
	state := *found
	active := enforce || state.Active
	enforced := mode != HookSpecModeOff && (mode == HookSpecModeAlways || state.SpecEnforced)
	if fresh {
		state.Active = active
		state.SpecEnforced = enforced
	}
	call := CodexCall{Session: rt.Clone(session), State: state, Active: active, Enforced: enforced, Worker: worker}
	if tool == "Bash" {
		command := strings.Join(codexTexts(input, "command"), " ")
		if found2 := codexShellReason(h, call, command); found2 != nil {
			return codexDeny(*found2)
		}
		return codexRecord(h, call, false, HookThrashSignalShell{command})
	}
	if ciIn([]string{"apply_patch", "Edit", "Write", "MultiEdit"}, tool) {
		return codexWrite(h, call, tool, input)
	}
	if active || worker {
		if found2 := hookHoldoutToolHit(h, tool, input, session.Cwd); found2 != nil {
			return codexDeny(hookHoldoutReasonBackticked(*found2))
		}
	}
	return codexAllow()
}
