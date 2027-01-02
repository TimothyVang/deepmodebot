package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type HookOmpEvent struct {
	Ev  jsonx.Value
	Ctx jsonx.Value
	Cwd string
	Sid string
	Sub bool
}

func hookOmpEvent(h *Host, payload jsonx.Value) HookOmpEvent {
	event, _ := payload.Get("event")
	context, _ := payload.Get("ctx")
	var ev jsonx.Value
	if event.IsObject() {
		ev = event
	} else {
		ev = payload
	}
	var ctx jsonx.Value
	if context.IsObject() {
		ctx = context
	} else {
		ctx = payload
	}
	sid := hookOmpSid(h, ev, ctx, payload)
	v, _ := ctx.Get("agent")
	sub := boardDisplay(v, "kind", "") == "sub"
	cwd := expandHome(h, hookCwd(ctx, hookCwd(payload, wsAbsolute(h, "."), "cwd"), "cwd"))
	return HookOmpEvent{Ev: ev, Ctx: ctx, Cwd: cwd, Sid: sid, Sub: sub}
}

func hookOmpRead(h *Host, sid string, inlineState jsonx.Value) HookOmpState {
	raw, _ := h.Fs.ReadText(hookOmpSessionPath(h, sid))
	state, err := jsonx.Decode[HookOmpState](raw)
	if err != nil {
		state = HookOmpState{Thrash: HookThrashState{}, Gates: HookTargetGates{}}
	}
	v, _ := inlineState.Get("specTurnArmed")
	state.SpecTurnArmed = rt.Or(v.AsBool(), state.SpecTurnArmed)
	v2, _ := inlineState.Get("hasEditedRepo")
	state.HasEditedRepo = rt.Or(v2.AsBool(), state.HasEditedRepo)
	v3, _ := inlineState.Get("specInjected")
	state.SpecInjected = rt.Or(v3.AsBool(), state.SpecInjected)
	v4, _ := inlineState.Get("resumeInjected")
	state.ResumeInjected = rt.Or(v4.AsBool(), state.ResumeInjected)
	if found := inlineState.Lookup("thrash"); found != nil {
		v5, err := jsonx.Decode[HookThrashState](found.Encode())
		if err != nil {
			v5 = state.Thrash
		}
		state.Thrash = v5
	}
	return state
}

func hookOmpFolder(h *Host, sid string) string {
	v, _ := rt.ParentPathIn(rt.HostFlavor(), hookOmpSessionPath(h, sid))
	return v
}

func hookOmpSave(h *Host, sid string, state HookOmpState) {
	if err := h.Fs.MakeDirAll(hookOmpFolder(h, sid)); err != nil {
		return
	}
	_ = h.Fs.WriteAtomic(hookOmpSessionPath(h, sid), []byte(jsonx.Encode(state)))
}

func hookOmpBlock(reason string) jsonx.Value {
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "block", B: jsonx.Bool(true)}, rt.Tuple2[string, jsonx.Value]{A: "reason", B: cockpitStr(reason)}})
}

func hookOmpNote(note *string) jsonx.Value {
	if note == nil {
		return cockpitObject([]rt.Tuple2[string, jsonx.Value]{})
	}
	msg := *note
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "note", B: cockpitStr(msg)}})
}

func hookOmpMessage(kind string, text, status string) jsonx.Value {
	var fields rt.Map[string, jsonx.Value]
	if !(text == "") {
		fields.Insert("message", cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "customType", B: cockpitStr(kind)}, rt.Tuple2[string, jsonx.Value]{A: "content", B: cockpitStr(text)}, rt.Tuple2[string, jsonx.Value]{A: "display", B: jsonx.Bool(false)}}))
	}
	if !(status == "") {
		fields.Insert("specStatus", cockpitStr(status))
	}
	return rulesObj(fields)
}

func hookOmpInlineBudget(e HookOmpEvent, fallback bool) bool {
	for _, source := range []jsonx.Value{e.Ctx, e.Ev} {
		quota, _ := source.Get("quota_budget")
		v, _ := quota.Get("max_subagents_per_task")
		if found := v.AsInt(); found != nil {
			return *found == 0
		}
	}
	found2 := hookString(e.Ctx, "taskSize")
	if found2 == nil {
		found := hookString(e.Ev, "taskSize")
		if found == nil {
			return fallback
		}
		found2 = new(*found)
	}
	size := *found2
	return size == "S" || size == "XS"
}

func hookOmpWorker(h *Host) string {
	return rt.Or(h.Env.Var("DEEPMODEBOT_WORKER_ID"), "")
}

func hookOmpSpawnBlock(h *Host, e HookOmpEvent, inlineOnly bool, context string) *jsonx.Value {
	if hookAllowNestedSubagents(h, context) {
		return nil
	}
	if e.Sub || hookIsNestedEnv(h, false) || !(hookOmpWorker(h) == "") {
		return new(hookOmpBlock(hookOmpNestedReason))
	}
	if hookOmpInlineBudget(e, inlineOnly) {
		return new(hookOmpBlock("The task budget calls for inline work. Use the available tools directly."))
	}
	return nil
}

func hookOmpSpawn(h *Host, e HookOmpEvent, state HookOmpState) jsonx.Value {
	if found := hookOmpSpawnBlock(h, e, state.InlineOnly, ""); found != nil {
		return *found
	}
	patterns := visualStrings(e.Ev, "patterns")
	if boardDisplay(e.Ev, "modelRole", "") == "" && slices.Contains(hookOverheadAgents, boardDisplay(e.Ev, "agent", "")) {
		v, _ := rt.At(patterns, 0)
		if v != "@smol" {
			_ = rt.InsertAt(&patterns, 0, "@smol")
			return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "model", B: modelList(patterns)}, rt.Tuple2[string, jsonx.Value]{A: "note", B: cockpitStr("deepmodebot: pinned overhead specialist to @smol")}})
		}
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{})
}

func hookOmpCanInspect(h *Host, state HookOmpState, root, sid string, mode HookSpecMode) bool {
	return mode != HookSpecModeAlways && !state.HasEditedRepo && len(state.Gates.Roots) == 0 && !hookHasSessionBoard(h, root, sid)
}

func hookOmpBegin(h *Host, state *HookOmpState, e HookOmpEvent, root string) {
	state.Thrash = HookThrashState{}
	prompt := boardDisplay(e.Ev, "prompt", "")
	state.RequestedPush = hookPushFromPrompt(h, root, prompt)
	inspection := hookInspectionPrompt(prompt)
	state.InlineOnly = hookOmpInlineBudget(e, inspection)
	mode := hookSpecRubricMode(h, root)
	state.InspectionTurn = inspection && (!state.SpecTurnArmed || state.InspectionTurn) && hookOmpCanInspect(h, *state, root, e.Sid, mode)
	state.SpecTurnArmed = mode != HookSpecModeOff
}

func hookSavedResumeHint(h *Host, root string) *rt.Tuple2[string, string] {
	query := "SELECT title FROM boards WHERE slug = ?1 AND (paused != 0 OR NOT EXISTS (SELECT 1 FROM specs) OR EXISTS (SELECT 1 FROM specs WHERE score != 100 OR status != 'verified'))"
	for _, slug := range hookBoardCandidates(h, root) {
		var out *rt.Tuple2[string, string]
		leave := func() (leave bool) {
			path, err := boardPath(h, root, slug)
			if err != nil {
				return false
			}
			db, err := openDB(path, true)
			if err != nil {
				return false
			}
			defer func() {
				SqliteClose(db)
			}()
			if err := execute(db, "PRAGMA busy_timeout=0"); err != nil {
				return false
			}
			stmt, err := prepareBound(db, query, []Param{ParamText{slug}})
			if err != nil {
				return false
			}
			defer func() {
				SqliteFinalize(stmt)
			}()
			v, _ := nextRow(db, stmt)
			if v {
				out = new(rt.Tuple2[string, string]{A: slug, B: columnText(stmt, 0)})
				return true
			}
			return false
		}()
		if leave {
			return out
		}
	}
	return nil
}

func hookOmpStart(h *Host, e HookOmpEvent) jsonx.Value {
	var out rt.Map[string, jsonx.Value]
	if found := rulesWatchNotice(h, e.Cwd, "omp"); found != nil {
		notice, err := jsonx.Parse(*found)
		if err != nil {
			notice = jsonx.Value{}
		}
		msg := boardDisplay(notice, "message", "")
		status := boardDisplay(notice, "status", "")
		if !(msg == "") {
			out.Insert("message", cockpitStr(msg))
			out.Insert("notify", cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "message", B: cockpitStr(msg)}, rt.Tuple2[string, jsonx.Value]{A: "type", B: cockpitStr("warning")}}))
		}
		if !(status == "") {
			out.Insert("status", cockpitStr(status))
		}
	}
	root := hookResolveProjectRoots(h, e.Cwd)[0]
	if hookHasSessionBoard(h, root, e.Sid) {
		st := hookSpecHookCheck(h, root, "stop", e.Sid, false, false, "")
		if !(st.Status == "") {
			out.Insert("specStatus", cockpitStr(st.Status))
		}
	}
	return rulesObj(out)
}

func hookOmpSavedMessage(h *Host, root, sid string) *string {
	if hookHasSessionBoard(h, root, sid) {
		return nil
	}
	found := hookSavedResumeHint(h, root)
	if found == nil {
		return nil
	}
	slug, title := (*found).A, (*found).B
	var session string
	if sid == "" {
		session = ""
	} else {
		session = " --session " + sid
	}
	return new("Saved Spec-to-100 board `" + slug + "`: " + title + "\nProof freshness not checked.\nTo resume this board in this session: `dmb resume --root " + root + " --slug " + slug + session + "`")
}

func hookOmpBefore(h *Host, e HookOmpEvent, state *HookOmpState) jsonx.Value {
	root := hookResolveProjectRoots(h, e.Cwd)[0]
	hookOmpBegin(h, state, e, root)
	if state.RequestedPush != nil {
		hookOmpSave(h, e.Sid, *state)
		return hookOmpMessage("deepmodebot-requested-push", hookPushDirective(*state.RequestedPush, e.Sid), "")
	}
	if !state.SpecTurnArmed || state.InspectionTurn {
		hookOmpSave(h, e.Sid, *state)
		return cockpitObject([]rt.Tuple2[string, jsonx.Value]{})
	}
	if hookHasSessionBoard(h, root, e.Sid) {
		st := hookSpecHookCheck(h, root, "stop", e.Sid, state.HasEditedRepo, false, "")
		hookOmpSave(h, e.Sid, *state)
		if st.Block || !(st.Status == "") {
			var v string
			if st.Block {
				v = st.Reason
			} else {
				v = ""
			}
			return hookOmpMessage("deepmodebot-spec-rubric", v, st.Status)
		}
	}
	var parts []string
	if !state.ResumeInjected {
		if found := hookOmpSavedMessage(h, root, e.Sid); found != nil {
			parts = append(parts, *found)
			state.ResumeInjected = true
		}
	}
	if !state.SpecInjected {
		state.SpecInjected = true
		parts = append(parts, hookSpecRubricDirective(e.Sid, HookHarnessKindOmp))
	}
	hookOmpSave(h, e.Sid, *state)
	return hookOmpMessage("deepmodebot-spec-rubric", strings.Join(parts, "\n\n"), "")
}

func hookOmpAbsolute(h *Host, cwd, target string) string {
	return wsAbsolute(h, nativeJoin(cwd, expandHome(h, target)))
}

func hookOmpTargets(tool string, input jsonx.Value) ([]string, int) {
	var raw []string
	if found := hookString(input, "path"); found != nil {
		raw = append(raw, *found)
	}
	for _, path := range visualStrings(input, "paths") {
		raw = append(raw, path)
	}
	if found2 := hookString(input, "input"); found2 != nil {
		for _, path2 := range hookExtractOmpEditTargets(*found2, tool == "edit") {
			raw = append(raw, path2)
		}
	}
	var seen rt.Set[string]
	var files []string
	for _, path2 := range raw {
		clean := hookStripOmpTargetWrappers(path2)
		if clean == "" || seen.Has(clean) {
			continue
		}
		seen.Insert(clean)
		if !hookIsSessionURL(clean) {
			files = append(files, clean)
		}
	}
	return files, seen.Len()
}

func hookOmpWritten(tool string, input jsonx.Value) (string, int) {
	var key string
	switch tool {
	case "edit":
		key = "input"
	case "write":
		key = "content"
	case "ast_edit":
		key = "rewrite"
	default:
		return "", 0
	}
	text := boardDisplay(input, key, "")
	count := 0
	if tool == "edit" {
		for _, line := range rt.Lines(text) {
			if strings.HasPrefix(line, "+") {
				count++
			}
		}
	} else if !(text == "") {
		count = len(rt.Split(text, "\n"))
	}
	return text, count
}

func hookOmpSlice(h *Host, root, cwd string, files []string) *string {
	worker := hookOmpWorker(h)
	if worker == "" {
		return nil
	}
	for _, target := range files {
		if hookIsAnyURL(target) {
			continue
		}
		path := hookOmpAbsolute(h, cwd, target)
		if hookIsWorkerSlicesPath(target) || hookIsWorkerSlicesPath(path) || hookIsWorkerSlicesPath(wsReal(h, path)) {
			return new(hookWorkerSliceAntiTamperReason)
		}
	}
	v, _ := h.Fs.Exists(nativeJoin(wsReal(h, root), ".scratch/slices/"+worker+".json"))
	if !v {
		return hookSliceDenyReason(h, root, "")
	}
	for _, target2 := range files {
		if hookIsAnyURL(target2) {
			return new("deepmodebot: " + target2 + " is outside the owned slice for " + worker)
		}
		if found := hookSliceDenyReason(h, root, hookOmpAbsolute(h, cwd, target2)); found != nil {
			return new(*found)
		}
	}
	return nil
}

func hookOmpWriteReason(h *Host, e HookOmpEvent, roots, files []string, tool string, input jsonx.Value) *string {
	root := roots[0]
	if found := hookOmpSlice(h, root, e.Cwd, files); found != nil {
		return new(*found)
	}
	allowed := slices.Clone(roots)
	for _, extra := range hookExtraWriteRootsFor(h, roots) {
		allowed = append(allowed, extra)
	}
	for _, target := range files {
		if hookIsAnyURL(target) || !hookPathInsideAny(h, wsReal(h, hookOmpAbsolute(h, e.Cwd, target)), allowed) {
			return new(hookContainmentDenyReason(root, target))
		}
	}
	sample, lines := hookOmpWritten(tool, input)
	for _, target2 := range files {
		path := wsReal(h, hookOmpAbsolute(h, e.Cwd, target2))
		if found2 := hookUIOrMotionContractDenyReason(h, root, path, target2, lines, sample); found2 != nil {
			return new(*found2)
		}
		if found3 := hookRustOnlyNoPythonDenyReason(h, root, path, target2); found3 != nil {
			return new(*found3)
		}
	}
	if found2 := hookRuleDenyReason(h, e.Cwd, files, ""); found2 != nil {
		return new(*found2)
	}
	for _, target3 := range files {
		path := hookOmpAbsolute(h, e.Cwd, target3)
		if found3 := hookAntiTamperWriteDenyReason(h, target3, path, wsReal(h, path)); found3 != nil {
			return new(*found3)
		}
	}
	return nil
}

func hookOmpWrite(h *Host, e HookOmpEvent, tool string, input jsonx.Value, state *HookOmpState) jsonx.Value {
	roots := hookResolveProjectRoots(h, e.Cwd)
	root := roots[0]
	files, count := hookOmpTargets(tool, input)
	if tool == "edit" && !(rt.Trim(boardDisplay(input, "input", "")) == "") && count == 0 {
		return hookOmpBlock("deepmodebot: omp edit payload had non-empty input with no parseable [PATH#TAG] or MV targets; blocking fail-closed.")
	}
	if found := hookOmpWriteReason(h, e, roots, files, tool, input); found != nil {
		return hookOmpBlock(*found)
	}
	mode := hookSpecRubricMode(h, root)
	enforced := !e.Sub && hookOmpWorker(h) == "" && mode != HookSpecModeOff && (state.SpecTurnArmed || mode == HookSpecModeAlways)
	for _, target := range files {
		path := wsReal(h, hookOmpAbsolute(h, e.Cwd, target))
		found2 := hookTargetCapture(h, &state.Gates, path, []string{root})
		if found2 == nil {
			return hookOmpBlock(hookContainmentDenyReason(root, target))
		}
		targetRoot := *found2
		hookOmpSave(h, e.Sid, *state)
		if !hookIsNonScratchRepoWrite(h, targetRoot, path) {
			continue
		}
		if enforced {
			pre := hookSpecHookCheck(h, targetRoot, "pre-write", e.Sid, false, true, path)
			if pre.Block {
				return hookOmpBlock(pre.Reason)
			}
		}
		state.HasEditedRepo = true
	}
	if len(files) == 0 {
		return cockpitObject([]rt.Tuple2[string, jsonx.Value]{})
	}
	note := hookRecordThrashSignal(&state.Thrash, HookThrashSignalEdit{hookOmpAbsolute(h, e.Cwd, files[0])})
	hookOmpSave(h, e.Sid, *state)
	return hookOmpNote(note)
}

func hookOmpShip(h *Host, dir string, sid, cmd string, bash bool, state HookOmpState) *string {
	if bash && state.RequestedPush != nil {
		checkout, err := hookPushCheckout(h, *state.RequestedPush, dir, cmd)
		if err != nil {
			failure := err.(DbError)
			return new(failure.Message)
		}
		if checkout != nil {
			mode := hookSpecRubricMode(h, *checkout)
			if mode == HookSpecModeOff {
				if found := hookShippedTreeMismatch(h, *checkout); found != nil {
					return new("Target " + *checkout + ": " + *found)
				}
			}
			if found2 := hookCheckPreShipVerdictForCmd(h, *checkout, sid, mode, true, true, cmd); found2 != nil {
				return new("Target " + *checkout + ": " + *found2)
			}
			return nil
		}
	}
	root := hookResolveProjectRoots(h, dir)[0]
	enforced := state.SpecTurnArmed || hookSpecRubricMode(h, root) == HookSpecModeAlways
	return hookTargetShip(h, state.Gates, root, sid, enforced, state.HasEditedRepo, cmd)
}

func hookOmpShell(h *Host, e HookOmpEvent, tool string, input jsonx.Value, state *HookOmpState) jsonx.Value {
	bash := tool == "bash"
	var v string
	if bash {
		v = "command"
	} else {
		v = "code"
	}
	raw := boardDisplay(input, v, "")
	var shell *string
	if bash {
		shell = new(raw)
	} else {
		shell = nil
	}
	if found := hookSessionShellDenyReason(h, e.Cwd, state.Gates.Roots, shell); found != nil {
		return hookOmpBlock(*found)
	}
	var cmd string
	if bash {
		cmd = raw
	} else {
		cmd = rt.Replace(rt.Replace(rt.Replace(raw, "`", " "), "}", " "), "]", " ")
	}
	if found2 := hookFindShellRewardHack(cmd); found2 != nil {
		return hookOmpBlock("deepmodebot anti-reward-hacking guard blocked \"" + *found2 + "\": " + hookRewardHackSuffixOmp)
	}
	local := hookCwd(input, "", "cwd")
	var dir string
	if local == "" {
		dir = e.Cwd
	} else {
		dir = hookOmpAbsolute(h, e.Cwd, local)
	}
	if found3 := hookHoldoutCommandHit(h, cmd, dir, !bash); found3 != nil {
		return hookOmpBlock(hookHoldoutReasonQuoted(*found3))
	}
	if found4 := hookWorkerSliceShellDenyReason(h, cmd); found4 != nil {
		return hookOmpBlock(*found4)
	}
	if hookIsShipCommand(cmd) {
		if found5 := hookOmpShip(h, dir, e.Sid, cmd, bash, *state); found5 != nil {
			return hookOmpBlock(*found5)
		}
	}
	var rule *string
	if bash {
		rule = hookRuleDenyReason(h, dir, []string{}, raw)
	} else {
		rule = hookEvalRuleDenyReason(h, dir, raw)
	}
	if rule != nil {
		return hookOmpBlock(*rule)
	}
	if !bash {
		return cockpitObject([]rt.Tuple2[string, jsonx.Value]{})
	}
	note := hookRecordThrashSignal(&state.Thrash, HookThrashSignalShell{raw})
	hookOmpSave(h, e.Sid, *state)
	return hookOmpNote(note)
}

func hookOmpTask(h *Host, e HookOmpEvent, input jsonx.Value, inlineOnly bool) jsonx.Value {
	context := boardDisplay(input, "context", "")
	if found := hookOmpSpawnBlock(h, e, inlineOnly, context); found != nil {
		return *found
	}
	if strings.Contains(context, "worker.md") {
		return cockpitObject([]rt.Tuple2[string, jsonx.Value]{})
	}
	root := hookResolveProjectRoots(h, e.Cwd)[0]
	tmp := nativeJoin(root, ".scratch/tmp")
	next := decisionFields(input)
	next.Insert("context", cockpitStr("Read skill://deepmodebot/worker.md before anything else.\nProject root: "+root+" | Scratch & TMPDIR: "+tmp+"\n"+context))
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "input", B: rulesObj(next)}})
}

func hookOmpTool(h *Host, e HookOmpEvent, state *HookOmpState) jsonx.Value {
	v, ok := e.Ev.Get("toolName")
	if !ok {
		v2, _ := e.Ev.Get("tool_name")
		v = v2
	}
	tool := rt.Or(v.AsString(), "")
	input, _ := e.Ev.Get("input")
	if !input.IsObject() {
		input = cockpitObject([]rt.Tuple2[string, jsonx.Value]{})
	}
	if state.InspectionTurn && !ciIn([]string{"read", "grep", "find", "ls"}, tool) {
		safe := false
		if tool == "bash" {
			if found := hookString(input, "command"); found != nil {
				safe = hookInspectionOnly(*found)
			}
		}
		if !safe {
			state.InspectionTurn = false
			hookOmpSave(h, e.Sid, *state)
		}
	}
	if tool == "task" {
		return hookOmpTask(h, e, input, state.InlineOnly)
	}
	if tool == "bash" || tool == "eval" {
		if e.Sub {
			state.RequestedPush = nil
		}
		return hookOmpShell(h, e, tool, input, state)
	}
	if found := hookHoldoutToolHit(h, tool, input, e.Cwd); found != nil {
		return hookOmpBlock(hookHoldoutReasonQuoted(*found))
	}
	if ciIn([]string{"write", "edit", "ast_edit"}, tool) {
		return hookOmpWrite(h, e, tool, input, state)
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{})
}

func hookOmpStop(h *Host, e HookOmpEvent, state *HookOmpState) jsonx.Value {
	root := hookResolveProjectRoots(h, e.Cwd)[0]
	if state.InspectionTurn && hookOmpCanInspect(h, *state, root, e.Sid, hookSpecRubricMode(h, root)) {
		return cockpitObject([]rt.Tuple2[string, jsonx.Value]{})
	}
	verdict := hookTargetStopRecovering(h, &state.Gates, root, e.Sid)
	if verdict != nil {
		hookOmpSave(h, e.Sid, *state)
		return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "decision", B: cockpitStr("block")}, rt.Tuple2[string, jsonx.Value]{A: "reason", B: cockpitStr(*verdict)}})
	}
	state.RequestedPush = nil
	hookOmpSave(h, e.Sid, *state)
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{})
}

func hookHandleOmpEvent(h *Host, eventKind string, payload jsonx.Value) jsonx.Value {
	if !payload.IsObject() {
		return cockpitObject([]rt.Tuple2[string, jsonx.Value]{})
	}
	e := hookOmpEvent(h, payload)
	kind := rt.Replace(eventKind, "_", "-")
	if !ciIn([]string{"session-start", "before-agent-start", "before-subagent-spawn", "tool-call", "session-stop"}, kind) {
		return cockpitObject([]rt.Tuple2[string, jsonx.Value]{})
	}
	if strings.Contains(eventKind, "-") && strings.Contains(eventKind, "_") {
		return cockpitObject([]rt.Tuple2[string, jsonx.Value]{})
	}
	if kind == "before-agent-start" && (e.Sub || boardDisplay(e.Ev, "reason", "") == "revive") || kind == "session-stop" && e.Sub {
		return cockpitObject([]rt.Tuple2[string, jsonx.Value]{})
	}
	if kind == "session-start" || kind == "before-agent-start" {
		hookPruneOldFiles(h, hookOmpFolder(h, e.Sid), hookMarkMaxAgeSecs)
		if kind == "session-start" {
			return hookOmpStart(h, e)
		}
	}
	v, _ := payload.Get("state")
	state := hookOmpRead(h, e.Sid, v)
	switch kind {
	case "before-agent-start":
		return hookOmpBefore(h, e, &state)
	case "before-subagent-spawn":
		return hookOmpSpawn(h, e, state)
	case "tool-call":
		return hookOmpTool(h, e, &state)
	case "session-stop":
		return hookOmpStop(h, e, &state)
	default:
		return cockpitObject([]rt.Tuple2[string, jsonx.Value]{})
	}
}

func hookOmpCLI(h *Host, args []string, raw string) (byte, error) {
	if len(args) == 0 {
		h.Stdio.Eprintln("usage: dmb hook omp <session-start|before-agent-start|before-subagent-spawn|tool-call|tool-result|session-stop>")
		return 1, nil
	}
	v2 := args[0]
	v, err := jsonx.Parse(raw)
	if err != nil {
		v = jsonx.Value{}
	}
	result := ompHook(h, v2, v)
	if err := h.Stdio.Write([]byte(result.Encode())); err != nil {
		return 0, err
	}
	if err := h.Stdio.Write([]byte("\n")); err != nil {
		return 0, err
	}
	return 0, nil
}
