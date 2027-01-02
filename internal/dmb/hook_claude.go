package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type ClaudeRun struct {
	Mark     string
	Sid      string
	Roots    []string
	State    HookSessionMark
	Loaded   bool
	Active   bool
	Enforced bool
	Worker   bool
}

func claudeResolveCwd(h *Host, event jsonx.Value) string {
	for _, raw := range []string{boardDisplay(event, "cwd", ""), rt.Or(h.Env.Var("CLAUDE_PROJECT_DIR"), "")} {
		if !(rt.Trim(raw) == "") {
			return expandHome(h, rt.Trim(raw))
		}
	}
	return wsAbsolute(h, ".")
}

func claudeAllowedRoots(h *Host, roots []string) []string {
	config := rt.Or(h.Env.Var("CLAUDE_CONFIG_DIR"), "")
	var dir string
	if config == "" {
		dir = nativeJoin(homeDir(h), ".claude")
	} else {
		dir = expandHome(h, config)
	}
	var allowed []string
	for _, root := range roots {
		allowed = append(allowed, wsReal(h, root))
	}
	for _, folder := range []string{"plans", "projects"} {
		allowed = append(allowed, wsReal(h, nativeJoin(dir, folder)))
	}
	for _, extra := range hookExtraWriteRootsFor(h, roots) {
		allowed = append(allowed, wsReal(h, extra))
	}
	return allowed
}

func claudeSample(name string, input jsonx.Value) (int, string) {
	var texts []string
	switch name {
	case "Write":
		texts = append(texts, boardDisplay(input, "content", ""))
	case "Edit":
		texts = append(texts, boardDisplay(input, "new_string", ""))
	case "NotebookEdit":
		texts = append(texts, boardDisplay(input, "new_source", ""))
	case "MultiEdit":
		for _, edit := range rulesRows(input, "edits") {
			if found := hookString(edit, "new_string"); found != nil {
				texts = append(texts, *found)
			}
		}
	default:
	}
	lines := 0
	for _, text := range texts {
		if !(text == "") {
			lines += len(rt.Lines(text))
		}
	}
	return lines, strings.Join(texts, "\n")
}

func claudeFinish(h *Host, run *ClaudeRun, edited bool, signal HookThrashSignal) *string {
	if !(run.Active || run.Enforced) || run.Mark == "" {
		return nil
	}
	if edited {
		run.State.EditedRepo = true
	}
	warning := hookRecordThrashSignal(&run.State.Thrash, signal)
	hookWriteMark(h, run.Mark, run.State, false)
	if warning != nil {
		return claudeContext("PreToolUse", *warning)
	}
	return nil
}

func claudeBash(h *Host, run *ClaudeRun, cmd string) *string {
	root := run.Roots[0]
	if run.Loaded {
		if found := hookSessionShellDenyReason(h, root, run.State.Gates.Roots, new(cmd)); found != nil {
			return claudeDeny(*found)
		}
	}
	if run.Worker {
		if found := hookWorkerSliceShellDenyReason(h, cmd); found != nil {
			return claudeDeny(*found)
		}
	}
	if !(run.Active || run.Enforced) {
		return nil
	}
	if found := hookFindShellRewardHack(cmd); found != nil {
		return claudeDeny("deepmodebot anti-reward-hacking guard blocked `" + *found + "`: " + hookRewardHackSuffixAgyClaude)
	}
	if hookIsShipCommand(cmd) {
		enforce := run.Enforced || run.State.SpecEnforced
		if found2 := hookTargetShip(h, run.State.Gates, root, run.Sid, enforce, run.State.EditedRepo, cmd); found2 != nil {
			return claudeDeny(*found2)
		}
	}
	if !run.Loaded {
		run.State.Active = run.Active
		run.State.SpecEnforced = run.Enforced
	}
	return claudeFinish(h, run, false, HookThrashSignalShell{cmd})
}

func claudeInactiveWrite(h *Host, root, target string, paths rt.Tuple2[string, string]) *string {
	abs, resolved := paths.A, paths.B
	if found := hookAntiTamperWriteDenyReason(h, target, abs, resolved); found != nil {
		return claudeDeny(*found)
	}
	if found2 := hookRustOnlyNoPythonDenyReason(h, root, resolved, target); found2 != nil {
		return claudeDeny(*found2)
	}
	return nil
}

func claudeWritePolicy(h *Host, root string, resolved, target string, input jsonx.Value, name string) *string {
	lines, sample := claudeSample(name, input)
	if found := hookUIOrMotionContractDenyReason(h, root, resolved, target, lines, sample); found != nil {
		return claudeDeny(*found)
	}
	if found2 := hookRustOnlyNoPythonDenyReason(h, root, resolved, target); found2 != nil {
		return claudeDeny(*found2)
	}
	return nil
}

func claudeWrite(h *Host, run *ClaudeRun, name string, input jsonx.Value, target, cwd string) *string {
	root := run.Roots[0]
	abs := hookAbsolute(h, target, cwd)
	resolved := wsReal(h, abs)
	if !(run.Active || run.Worker || run.Enforced) {
		return claudeInactiveWrite(h, root, target, rt.Tuple2[string, string]{A: abs, B: resolved})
	}
	if run.Worker {
		if found := hookSliceDenyReason(h, root, abs); found != nil {
			return claudeDeny(*found)
		}
	}
	allowed := hookPathInsideAny(h, resolved, claudeAllowedRoots(h, run.Roots))
	if run.Active && !allowed {
		return claudeDeny(hookContainmentDenyReason(root, target))
	}
	if allowed {
		if found := claudeWritePolicy(h, root, resolved, target, input, name); found != nil {
			return new(*found)
		}
	}
	if found := hookAntiTamperWriteDenyReason(h, target, abs, resolved); found != nil {
		return claudeDeny(*found)
	}
	found2 := hookTargetCapture(h, &run.State.Gates, resolved, run.Roots)
	if found2 == nil {
		if allowed && !hookPathInsideAny(h, resolved, run.Roots) && !hookPathInsideAny(h, resolved, hookExtraWriteRootsFor(h, run.Roots)) {
			return nil
		}
		return claudeDeny(hookContainmentDenyReason(root, target))
	}
	hookWriteMark(h, run.Mark, run.State, false)
	edited := !run.Worker && hookIsNonScratchRepoWrite(h, *found2, abs)
	if edited && run.Enforced {
		pre := hookSpecHookCheck(h, *found2, "pre-write", run.Sid, false, true, abs)
		if pre.Block {
			var v string
			if pre.Reason == "" {
				v = "Spec-to-100 board required before editing"
			} else {
				v = pre.Reason
			}
			return claudeDeny(v)
		}
	}
	return claudeFinish(h, run, edited, HookThrashSignalEdit{abs})
}

func claudeHoldout(h *Host, name string, input jsonx.Value, cmd, cwd string) *string {
	var hit *string
	if name == "Bash" {
		hit = hookHoldoutCommandHit(h, cmd, cwd, false)
	} else {
		hit = hookHoldoutToolHit(h, name, input, cwd)
	}
	if hit != nil {
		return claudeDeny(hookHoldoutReasonBackticked(*hit))
	}
	return nil
}

func claudeAgentRequest(h *Host, input jsonx.Value) *string {
	if hookIsNestedEnv(h, false) && !hookAllowNestedSubagents(h, boardDisplay(input, "prompt", "")) {
		return claudeDeny(hookClaudeNestedReason)
	}
	return nil
}

func claudeLoadRun(h *Host, forceActive bool, cwd string, mark, sid string) ClaudeRun {
	saved := claudeReadMark(h, mark)
	roots := hookResolveProjectRoots(h, cwd)
	spec := hookSpecRubricMode(h, roots[0])
	loaded := saved != nil
	found := saved
	if found == nil {
		found = new(HookSessionMark{Thrash: HookThrashState{}, Gates: HookTargetGates{}})
	}
	state := *found
	active := forceActive || state.Active
	enforced := !(spec == HookSpecModeOff) && (state.SpecEnforced || spec == HookSpecModeAlways)
	worker := !(rt.Or(h.Env.Var("DEEPMODEBOT_WORKER_ID"), "") == "")
	return ClaudeRun{Mark: mark, Sid: sid, Roots: roots, State: state, Loaded: loaded, Active: active, Enforced: enforced, Worker: worker}
}

func claudeEvent(h *Host, mode, dir string, event jsonx.Value) *string {
	if !event.IsObject() {
		return nil
	}
	sid := hookSanitizeID(boardDisplay(event, "session_id", ""))
	mark := claudeMarkPath(dir, sid)
	cwd := claudeResolveCwd(h, event)
	if mode == "session-notice" {
		return rulesWatchNotice(h, cwd, "claude")
	}
	if mode == "stop" || mode == "activate" {
		roots := hookResolveProjectRoots(h, cwd)
		if mode == "stop" {
			return claudeStop(h, roots[0], sid, mark)
		}
		return claudeActivate(h, roots[0], sid, mark, event)
	}
	name := boardDisplay(event, "tool_name", "")
	input, _ := event.Get("tool_input")
	if !input.IsObject() {
		return nil
	}
	write := ciIn([]string{"Write", "Edit", "MultiEdit", "NotebookEdit"}, name)
	v, ok2 := input.Get("file_path")
	if !ok2 {
		v2, _ := input.Get("notebook_path")
		v = v2
	}
	target := rt.Or(v.AsString(), "")
	cmd := boardDisplay(input, "command", "")
	if name == "Bash" {
		if found := hookRuleDenyReason(h, cwd, []string{}, cmd); found != nil {
			return claudeDeny(*found)
		}
	} else if write && !(target == "") {
		if found := hookRuleDenyReason(h, cwd, []string{target}, ""); found != nil {
			return claudeDeny(*found)
		}
	}
	if name == "Agent" {
		return claudeAgentRequest(h, input)
	}
	run := claudeLoadRun(h, mode != "if-active", cwd, mark, sid)
	if run.Active || run.Worker {
		if found := claudeHoldout(h, name, input, cmd, cwd); found != nil {
			return new(*found)
		}
	}
	if name == "Bash" {
		return claudeBash(h, &run, cmd)
	}
	if write && !(target == "") {
		return claudeWrite(h, &run, name, input, target, cwd)
	}
	return nil
}

func hookClaudeCLI(h *Host, args []string, raw string) (byte, error) {
	event, err := jsonx.Parse(raw)
	if err != nil {
		h.Stdio.Eprintln("deepmodebot contain guard: unreadable hook input; not blocking")
		return 0, nil
	}
	v, ok := rt.At(args, 0)
	if !ok {
		v = "enforce"
	}
	v2, _ := rt.At(args, 1)
	if found := claudeHook(h, v, v2, event); found != nil {
		if err := h.Stdio.Write([]byte(*found + "\n")); err != nil {
			return 0, err
		}
	}
	return 0, nil
}
