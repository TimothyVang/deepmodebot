package dmb

import (
	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type AgyMark struct {
	Active         bool            `json:"active"`
	MapInjected    bool            `json:"mapInjected"`
	SpecInjected   bool            `json:"specInjected"`
	ResumeInjected bool            `json:"resumeInjected"`
	SpecEnforced   bool            `json:"specEnforced"`
	EditedRepo     bool            `json:"editedRepo"`
	Thrash         HookThrashState `json:"thrash"`
	Gates          HookTargetGates `json:"gates"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *AgyMark) SetDefaults() {
	v.Thrash = HookThrashState{}
	v.Gates = HookTargetGates{}
}

type AgySession struct {
	Sid      string
	Mark     string
	Cwd      string
	Roots    []string
	State    AgyMark
	Marked   bool
	Active   bool
	Worker   bool
	Enforced bool
}

func agyData(h *Host) string {
	dir := rt.Or(h.Env.Var("PLUGIN_DATA"), "")
	if !(dir == "") {
		return dir
	}
	return nativeJoin(homeDir(h), ".gemini/antigravity/deepmodebot-guard")
}

func agyMark(h *Host, id string) string {
	sid := hookSanitizeID(id)
	if sid == "" {
		return ""
	}
	return nativeJoin(nativeJoin(agyData(h), "active-sessions"), sid)
}

func agyReadMark(h *Host, path string) *AgyMark {
	if path == "" || cqSymlink(h, path) {
		return nil
	}
	raw, err := h.Fs.ReadText(path)
	if err != nil {
		return nil
	}
	// A legacy marker may be empty or have only a subset of the current fields.
	obj, err := jsonx.Parse(rt.Trim(raw))
	if err != nil {
		obj = jsonx.Value{}
	}
	v, _ := obj.Get("active")
	v4 := rt.Or(v.AsBool(), true)
	v5 := mcpBool(obj, "mapInjected")
	v6 := mcpBool(obj, "specInjected")
	v7 := mcpBool(obj, "resumeInjected")
	v8 := mcpBool(obj, "specEnforced")
	v9 := mcpBool(obj, "editedRepo")
	v2, _ := obj.Get("thrash")
	v3, err := jsonx.Decode[HookThrashState](jsonx.Encode(v2))
	if err != nil {
		v3 = HookThrashState{}
	}
	v10, _ := obj.Get("gates")
	v11, err := jsonx.Decode[HookTargetGates](jsonx.Encode(v10))
	if err != nil {
		v11 = HookTargetGates{}
	}
	return new(AgyMark{
		Active:         v4,
		MapInjected:    v5,
		SpecInjected:   v6,
		ResumeInjected: v7,
		SpecEnforced:   v8,
		EditedRepo:     v9,
		Thrash:         v3,
		Gates:          v11,
	})
}

func agySave(h *Host, path string, state AgyMark, prune bool) {
	if path == "" {
		return
	}
	dir, err := rt.ParentPathIn(rt.HostFlavor(), path)
	if err != nil {
		return
	}
	if cqSymlink(h, dir) || cqSymlink(h, path) {
		return
	}
	if err := h.Fs.MakeDirAll(dir); err != nil {
		return
	}
	if prune {
		hookPruneOldFiles(h, dir, hookMarkMaxAgeSecs)
	}
	_ = h.Fs.WriteAtomic(path, []byte(jsonx.Encode(state)))
}

func agySession(h *Host, event jsonx.Value) AgySession {
	sid := hookSanitizeID(agyFirst(event, []string{"conversationId", "session_id"}, ""))
	mark := agyMark(h, sid)
	prior := agyReadMark(h, mark)
	cwd := hookCwd(event, "", "cwd")
	if cwd == "" {
		for _, path := range visualStrings(event, "workspacePaths") {
			if !(rt.Trim(path) == "") {
				cwd = rt.Trim(path)
				break
			}
		}
	}
	if cwd == "" {
		v, err := h.Fs.Resolve(".")
		if err != nil {
			v = "."
		}
		cwd = v
	} else {
		cwd = hookExpandUserPath(h, cwd)
	}
	roots := hookResolveProjectRoots(h, cwd)
	marked := prior != nil
	found := prior
	if found == nil {
		found = new(AgyMark{Thrash: HookThrashState{}, Gates: HookTargetGates{}})
	}
	return AgySession{Sid: sid, Mark: mark, Cwd: cwd, Roots: roots, Marked: marked, State: *found}
}

func agyStep(kind, message string) jsonx.Value {
	metadata := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "source", B: cockpitStr("deepmodebot")}, rt.Tuple2[string, jsonx.Value]{A: "kind", B: cockpitStr(kind)}})
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "systemMessage", B: cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "systemMessage", B: cockpitStr(message)}, rt.Tuple2[string, jsonx.Value]{A: "metadata", B: metadata}})}})
}

func agyClaimNotice(h *Host, sid string, fresh bool) bool {
	if sid == "" {
		return fresh
	}
	dir := nativeJoin(agyData(h), "rules-notice")
	path := nativeJoin(dir, sid)
	if fileExists(h, path) || cqSymlink(h, dir) || cqSymlink(h, path) {
		return false
	}
	if err := h.Fs.MakeDirAll(dir); err != nil {
		return true
	}
	hookPruneOldFiles(h, dir, hookMarkMaxAgeSecs)
	_ = h.Fs.WriteText(path, "")
	return true
}

func agyActivation(prompt string) (bool, bool) {
	active := compileRule("^\\s*/(?:deepmodebot:)?(?:deep|deepmodebot|suggest|research|tournament|review-pr|land-pr|pr-thread|show|contribute|project-brief)\\b")
	read := compileRule("^\\s*/(?:deepmodebot:)?(?:review-pr|pr-thread|show)\\b")
	return findRule(active, prompt, 0) != nil, findRule(read, prompt, 0) != nil
}

func agyRulesNotice(h *Host, session AgySession, fresh bool, steps *[]jsonx.Value) {
	if agyClaimNotice(h, session.Sid, fresh) {
		if found := rulesWatchNotice(h, session.Cwd, "agy"); found != nil {
			v, err := jsonx.Parse(*found)
			if err != nil {
				v = jsonx.Value{}
			}
			msg := boardDisplay(v, "systemMessage", "")
			if !(msg == "") {
				*steps = append(*steps, agyStep("rules-notice", msg))
			}
		}
	}
}

func agyActivationSteps(h *Host, session AgySession, activated bool, quiet, enforce bool, state *AgyMark, steps *[]jsonx.Value) {
	if activated && !state.MapInjected {
		if found := hookBuildWorkspaceOverview(h, session.Cwd, quiet); found != nil {
			state.MapInjected = true
			agySave(h, session.Mark, *state, false)
			*steps = append(*steps, agyStep("workspace-map", "deepmodebot workspace-map (auto-injected):\n"+*found))
		}
	}
	if enforce && !state.SpecInjected && !quiet {
		state.SpecInjected = true
		agySave(h, session.Mark, *state, false)
		*steps = append(*steps, agyStep("spec-rubric", hookSpecRubricDirective(session.Sid, HookHarnessKindAgy)))
	}
	if activated && !quiet && cqEnabled(h, session.Cwd) {
		*steps = append(*steps, agyStep("code-quality", hookCodeQualityDirective()))
	}
}

func agyInvocation(h *Host, event jsonx.Value, session AgySession) jsonx.Value {
	var steps []jsonx.Value
	root := session.Roots[0]
	mode := hookSpecRubricMode(h, root)
	v, _ := event.Get("invocationNum")
	fresh := rt.Or(v.AsInt64(), 1) <= 1
	agyRulesNotice(h, session, fresh, &steps)
	prompt := agyFirst(event, []string{"lastUserInput", "prompt"}, "")
	activated, read := agyActivation(prompt)
	quiet := hookQuietContext(read, mode, prompt)
	state := rt.Clone(session.State)
	enabled := activated || mode == HookSpecModeAlways || state.Active
	enforce := mode != HookSpecModeOff && !read
	if enabled {
		state.Active = activated || state.Active
		state.SpecEnforced = enforce || state.SpecEnforced
		if fresh {
			state.Thrash = HookThrashState{}
		}
		agySave(h, session.Mark, state, true)
	}
	if fresh && mode != HookSpecModeOff && !quiet && !state.ResumeInjected {
		if found := hookUnfinishedBoardResumeMessage(h, root, session.Sid); found != nil {
			state.ResumeInjected = true
			agySave(h, session.Mark, state, false)
			steps = append(steps, agyStep("spec-resume", *found))
		}
	}
	if fresh && enabled {
		agyActivationSteps(h, session, activated, quiet, enforce, &state, &steps)
	}
	if len(steps) == 0 {
		return cockpitObject([]rt.Tuple2[string, jsonx.Value]{})
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "injectSteps", B: tourRows(steps)}})
}

func agyStop(h *Host, session AgySession) jsonx.Value {
	state := rt.Clone(session.State)
	verdict := hookTargetStop(h, &state.Gates, session.Roots[0], session.Sid)
	agySave(h, session.Mark, state, false)
	if verdict == nil {
		return cockpitObject([]rt.Tuple2[string, jsonx.Value]{})
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "decision", B: cockpitStr("continue")}, rt.Tuple2[string, jsonx.Value]{A: "reason", B: cockpitStr(*verdict)}})
}
