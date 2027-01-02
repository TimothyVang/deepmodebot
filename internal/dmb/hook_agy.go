package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func agyAllow() jsonx.Value {
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "decision", B: cockpitStr("allow")}})
}

func agyDeny(reason string) jsonx.Value {
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "decision", B: cockpitStr("deny")}, rt.Tuple2[string, jsonx.Value]{A: "reason", B: cockpitStr(reason)}})
}

func agySpawn(h *Host, args jsonx.Value, swarm bool) jsonx.Value {
	v, v2 := args.Get("Prompt")
	ok := rt.TryOK(v, v2, rt.NotFound{}).Err == nil
	if !ok {
		v3, v4 := args.Get("prompt")
		ok = !(rt.TryOK(v3, v4, rt.NotFound{}).Err == nil)
	}
	upper := ok
	var key string
	if upper {
		key = "Prompt"
	} else {
		key = "prompt"
	}
	var prompt string
	if swarm {
		prompt = agyFirst(args, []string{"brief", "Brief", "prompt", "Prompt"}, "")
	} else {
		prompt = boardDisplay(args, key, "")
	}
	if hookIsNestedEnv(h, true) && !hookAllowNestedSubagents(h, prompt) {
		return agyDeny(hookAgyNestedReason)
	}
	if swarm {
		return agyAllow()
	}
	var fields []rt.Tuple2[string, jsonx.Value]
	agent := boardDisplay(args, "TypeName", "")
	model := boardDisplay(args, "Model", "")
	if slices.Contains(hookOverheadAgents, agent) && (model == "" || model == "inherit") {
		var v5 string
		if agent == "scout" {
			v5 = "flash_lite"
		} else {
			v5 = "flash"
		}
		fields = append(fields, rt.Tuple2[string, jsonx.Value]{A: "Model", B: cockpitStr(v5)})
	}
	if !strings.Contains(prompt, "worker.md") {
		fields = append(fields, rt.Tuple2[string, jsonx.Value]{A: key, B: cockpitStr("Read " + hookWorkerBriefPath(h) + " before anything else.\n" + prompt)})
	}
	if len(fields) == 0 {
		return agyAllow()
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "decision", B: cockpitStr("allow")}, rt.Tuple2[string, jsonx.Value]{A: "overwrite", B: cockpitObject(fields)}})
}

func agyNormalized(call AgyCall) string {
	if call.Kind == AgyKindShell {
		return call.Command
	}
	return rt.Replace(rt.Replace(rt.Replace(call.Command, "`", " "), "}", " "), "]", " ")
}

func agyRules(h *Host, session AgySession, call AgyCall) *string {
	if call.Kind == AgyKindShell || call.Kind == AgyKindEval || call.Kind == AgyKindWorkflow {
		var shell *string
		if call.Kind == AgyKindShell {
			shell = new(call.Command)
		} else {
			shell = nil
		}
		fence := hookSessionShellDenyReason(h, session.Cwd, session.Roots, shell)
		if fence != nil {
			return fence
		}
		if call.Kind == AgyKindShell {
			return hookRuleDenyReason(h, call.Cwd, []string{}, call.Command)
		}
		return hookEvalRuleDenyReason(h, call.Cwd, call.Command)
	}
	var paths []string
	for _, target := range call.Targets {
		if !hookIsAnyURL(target) {
			paths = append(paths, target)
		}
	}
	if len(paths) == 0 {
		return nil
	}
	return hookRuleDenyReason(h, session.Cwd, paths, "")
}

func agyHoldout(h *Host, call AgyCall) *string {
	if call.Kind == AgyKindShell {
		return hookHoldoutCommandHit(h, call.Command, call.Cwd, false)
	}
	if call.Kind == AgyKindEval || call.Kind == AgyKindWorkflow {
		hit := hookHoldoutCommandHit(h, agyNormalized(call), call.Cwd, true)
		if hit != nil || call.Script == "" {
			return hit
		}
		return hookHoldoutToolHit(h, "read_file", cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "Path", B: cockpitStr(call.Script)}}), call.Cwd)
	}
	return hookHoldoutToolHit(h, call.Name, call.Args, call.Cwd)
}

func agyInactive(h *Host, session AgySession, call AgyCall) jsonx.Value {
	root := session.Roots[0]
	if session.Worker {
		if call.Kind == AgyKindShell || call.Kind == AgyKindEval {
			if found := hookWorkerSliceShellDenyReason(h, call.Command); found != nil {
				return agyDeny(*found)
			}
		}
		for _, target := range call.Targets {
			if hookIsAnyURL(target) {
				continue
			}
			if found := hookSliceDenyReason(h, root, hookAbsolute(h, target, session.Cwd)); found != nil {
				return agyDeny(*found)
			}
		}
	}
	for _, target := range call.Targets {
		if hookIsAnyURL(target) {
			continue
		}
		abs := hookAbsolute(h, target, session.Cwd)
		resolved := wsReal(h, abs)
		if found := hookAntiTamperWriteDenyReason(h, target, abs, resolved); found != nil {
			return agyDeny(*found)
		}
		if found2 := hookRustOnlyNoPythonDenyReason(h, root, resolved, target); found2 != nil {
			return agyDeny(*found2)
		}
	}
	return agyAllow()
}

func agyRecord(h *Host, session *AgySession, signal HookThrashSignal) jsonx.Value {
	if session.Mark == "" {
		return agyAllow()
	}
	note := hookRecordThrashSignal(&session.State.Thrash, signal)
	agySave(h, session.Mark, session.State, false)
	if note != nil {
		return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "decision", B: cockpitStr("allow")}, rt.Tuple2[string, jsonx.Value]{A: "systemMessage", B: cockpitStr(*note)}})
	}
	return agyAllow()
}

func agyCommand(h *Host, session *AgySession, call AgyCall) jsonx.Value {
	if call.Kind == AgyKindWorkflow {
		desc := agyFirst(call.Args, []string{"Description", "description"}, "")
		if hookIsNestedEnv(h, true) && !hookAllowNestedSubagents(h, desc+"\n"+call.Command) {
			return agyDeny(hookAgyNestedReason)
		}
		if call.Command == "" {
			return agyAllow()
		}
	}
	text := agyNormalized(call)
	if found := hookFindShellRewardHack(text); found != nil {
		return agyDeny("deepmodebot anti-reward-hacking guard blocked \"" + *found + "\": " + hookRewardHackSuffixAgyClaude)
	}
	if found2 := hookWorkerSliceShellDenyReason(h, text); found2 != nil {
		return agyDeny(*found2)
	}
	if hookIsShipCommand(text) {
		roots := hookResolveProjectRoots(h, call.Cwd)
		found3 := agyReadMark(h, session.Mark)
		if found3 == nil {
			found3 = new(AgyMark{Thrash: HookThrashState{}, Gates: HookTargetGates{}})
		}
		state := *found3
		enforced := state.SpecEnforced || session.Enforced
		edited := session.State.EditedRepo || state.EditedRepo
		if found4 := hookTargetShip(h, state.Gates, roots[0], session.Sid, enforced, edited, text); found4 != nil {
			return agyDeny(*found4)
		}
	}
	if call.Kind != AgyKindShell {
		return agyAllow()
	}
	if !session.Marked {
		session.State.Active = session.Active
		session.State.SpecEnforced = session.Enforced
	}
	return agyRecord(h, session, HookThrashSignalShell{text})
}

func agyWriteTarget(h *Host, session *AgySession, target string, allowed []string, lines int, text string) *string {
	root := session.Roots[0]
	if hookIsAnyURL(target) {
		if session.Active {
			return new(hookContainmentDenyReason(root, target))
		}
		return nil
	}
	abs := hookAbsolute(h, target, session.Cwd)
	slice := hookSliceDenyReason(h, root, abs)
	if slice != nil {
		return slice
	}
	resolved := wsReal(h, abs)
	insideRoots := hookPathInsideAny(h, resolved, allowed)
	if session.Active && !insideRoots {
		return new(hookContainmentDenyReason(root, target))
	}
	if insideRoots {
		ui := hookUIOrMotionContractDenyReason(h, root, resolved, target, lines, text)
		if ui != nil {
			return ui
		}
		policy := hookRustOnlyNoPythonDenyReason(h, root, resolved, target)
		if policy != nil {
			return policy
		}
	}
	tamper := hookAntiTamperWriteDenyReason(h, target, abs, resolved)
	if tamper != nil {
		return tamper
	}
	found := hookTargetCapture(h, &session.State.Gates, resolved, session.Roots)
	if found == nil {
		if insideRoots && !hookPathInsideAny(h, resolved, session.Roots) && !hookPathInsideAny(h, resolved, hookExtraWriteRootsFor(h, session.Roots)) {
			return nil
		}
		return new(hookContainmentDenyReason(root, target))
	}
	agySave(h, session.Mark, session.State, false)
	if session.Worker || !hookIsNonScratchRepoWrite(h, *found, abs) {
		return nil
	}
	if session.Enforced {
		check := hookSpecHookCheck(h, *found, "pre-write", session.Sid, false, true, abs)
		if check.Block {
			return new(check.Reason)
		}
	}
	if !session.State.EditedRepo && !(session.Mark == "") {
		session.State.EditedRepo = true
		agySave(h, session.Mark, session.State, false)
	}
	return nil
}

func agyWrite(h *Host, session *AgySession, event jsonx.Value, call AgyCall) jsonx.Value {
	if len(call.Targets) == 0 {
		return agyAllow()
	}
	session.Roots = agyRoots(h, *session, event)
	allowed := agyAllowed(h, session.Roots, event)
	lines, text := agyWritten(call.Args, call.Kind == AgyKindOmpEdit)
	first := ""
	for _, target := range call.Targets {
		if found := agyWriteTarget(h, session, target, allowed, lines, text); found != nil {
			return agyDeny(*found)
		}
		if first == "" && !hookIsAnyURL(target) {
			first = hookAbsolute(h, target, session.Cwd)
		}
	}
	if first == "" {
		return agyAllow()
	}
	return agyRecord(h, session, HookThrashSignalEdit{first})
}

func agyTool(h *Host, session *AgySession, event, tool jsonx.Value, enforce bool) jsonx.Value {
	call := agyCall(h, tool, session.Cwd)
	if call.Kind == AgyKindOmpEdit && call.RawCount == 0 && !(rt.Trim(boardDisplay(call.Args, "input", "")) == "") {
		return agyDeny("deepmodebot: omp edit payload had non-empty input with no parseable [PATH#TAG] or MV targets; blocking fail-closed.")
	}
	if call.Kind == AgyKindWorkflow {
		allowed := agyAllowed(h, agyRoots(h, *session, event), event)
		if found := agyWorkflow(h, &call, allowed); found != nil {
			return agyDeny(*found)
		}
	}
	if found := agyRules(h, *session, call); found != nil {
		return agyDeny(*found)
	}
	parent := agyMark(h, rt.Or(h.Env.Var("AGY_PARENT_CONVERSATION_ID"), ""))
	ok := enforce || session.State.Active
	if !ok {
		found2 := agyReadMark(h, parent)
		if found2 == nil {
			found2 = new(AgyMark{Thrash: HookThrashState{}, Gates: HookTargetGates{}})
		}
		ok = found2.Active
	}
	session.Active = ok
	mode := hookSpecRubricMode(h, session.Roots[0])
	session.Enforced = mode != HookSpecModeOff && (session.State.SpecEnforced || mode == HookSpecModeAlways)
	session.Worker = !(rt.Or(h.Env.Var("DEEPMODEBOT_WORKER_ID"), "") == "")
	if session.Active || session.Worker {
		if found3 := agyHoldout(h, call); found3 != nil {
			return agyDeny(hookHoldoutReasonQuoted(*found3))
		}
	}
	if !session.Active && !session.Enforced {
		return agyInactive(h, *session, call)
	}
	switch call.Kind {
	case AgyKindSpawn, AgyKindSwarm:
		return agySpawn(h, call.Args, call.Kind == AgyKindSwarm)
	case AgyKindShell, AgyKindEval, AgyKindWorkflow:
		return agyCommand(h, session, call)
	case AgyKindWrite, AgyKindOmpEdit:
		return agyWrite(h, session, event, call)
	case AgyKindRead, AgyKindOther:
		return agyAllow()
	default:
		panic("unreachable")
	}
}

func agyEvent(h *Host, event jsonx.Value, enforce bool) jsonx.Value {
	if !event.IsObject() {
		return cockpitObject([]rt.Tuple2[string, jsonx.Value]{})
	}
	hook := hookString(event, "hookEventName")
	if rt.Equal(hook, new("Stop")) {
		reason := boardDisplay(event, "terminationReason", "")
		if !(reason == "") && reason != "NO_TOOL_CALL" {
			return cockpitObject([]rt.Tuple2[string, jsonx.Value]{})
		}
		return agyStop(h, agySession(h, event))
	}
	tool, _ := event.Get("toolCall")
	session := agySession(h, event)
	if rt.Equal(hook, new("PreToolUse")) || hook == nil && !tool.IsNull() {
		return agyTool(h, &session, event, tool, enforce)
	}
	return agyInvocation(h, event, session)
}

func hookAgyCLI(h *Host, args []string, raw string) (byte, error) {
	start := 0
	for strings.HasPrefix(raw[start:len(raw)], "\ufeff") {
		start += 3
	}
	event, err := jsonx.Parse(raw[start:len(raw)])
	if err != nil {
		h.Stdio.Eprintln("deepmodebot contain guard: unreadable hook input; not blocking")
		if err := h.Stdio.Write([]byte("{}\n")); err != nil {
			return 0, err
		}
		return 0, nil
	}
	v, _ := rt.At(args, 0)
	response := agyHook(h, event, v == "enforce")
	if err := h.Stdio.Write([]byte(simJSON(response) + "\n")); err != nil {
		return 0, err
	}
	return 0, nil
}
