package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func claudeMarkPath(dir, sid string) string {
	if dir == "" || sid == "" {
		return ""
	}
	return nativeJoin(nativeJoin(dir, "active-sessions"), sid)
}

func claudeReadMark(h *Host, path string) *HookSessionMark {
	if path == "" || cqSymlink(h, path) || !fileExists(h, path) {
		return nil
	}
	raw, err := h.Fs.ReadText(path)
	if err != nil {
		return nil
	}
	// An empty file is the legacy active-session marker. Decode fields independently.
	obj, err := jsonx.Parse(rt.Trim(raw))
	if err != nil {
		obj = jsonx.Value{}
	}
	v, _ := obj.Get("thrash")
	thrash, err := jsonx.Decode[HookThrashState](jsonx.Encode(v))
	if err != nil {
		thrash = HookThrashState{}
	}
	v2, _ := obj.Get("gates")
	gates, err := jsonx.Decode[HookTargetGates](jsonx.Encode(v2))
	if err != nil {
		gates = HookTargetGates{}
	}
	v3, _ := obj.Get("active")
	return new(HookSessionMark{
		Active:         rt.Or(v3.AsBool(), true),
		SpecEnforced:   mcpBool(obj, "spec_enforced"),
		SpecInjected:   mcpBool(obj, "spec_injected"),
		ResumeInjected: mcpBool(obj, "resume_injected"),
		EditedRepo:     mcpBool(obj, "edited_repo"),
		Thrash:         thrash,
		Gates:          gates,
	})
}

func claudeDeny(reason string) *string {
	return new(`{"hookSpecificOutput": {"hookEventName": "PreToolUse", "permissionDecision": "deny", "permissionDecisionReason": ` + jsonx.Encode(reason) + "}}")
}

func claudeContext(event, body string) *string {
	return new(`{"hookSpecificOutput":{"additionalContext":` + jsonx.Encode(body) + ",\"hookEventName\":" + jsonx.Encode(event) + "}}")
}

func claudeStopOutput(reason string) string {
	return `{"decision":"block","reason":` + jsonx.Encode(reason) + "}"
}

func claudeStop(h *Host, root string, sid, mark string) *string {
	found := claudeReadMark(h, mark)
	if found == nil {
		found = new(HookSessionMark{Thrash: HookThrashState{}, Gates: HookTargetGates{}})
	}
	state := *found
	verdict := hookTargetStop(h, &state.Gates, root, sid)
	hookWriteMark(h, mark, state, false)
	if verdict == nil {
		return nil
	}
	return new(claudeStopOutput(*verdict))
}

func claudeActivation(prompt string) (bool, bool) {
	activate := compileRule("^\\s*/(?:deepmodebot:|(?:deep|deepmodebot|suggest|research|tournament|review-pr|land-pr|pr-thread|contribute|project-brief)\\b)")
	readOnly := compileRule("(?i)^\\s*/(?:deepmodebot:)?(?:review-pr|pr-thread|show)\\b")
	return findRule(activate, prompt, 0) != nil, findRule(readOnly, prompt, 0) != nil
}

func claudeActivate(h *Host, root string, sid, mark string, event jsonx.Value) *string {
	if mark == "" {
		return nil
	}
	spec := hookSpecRubricMode(h, root)
	prompt := boardDisplay(event, "prompt", "")
	activate, readOnly := claudeActivation(prompt)
	quiet := hookQuietContext(readOnly, spec, prompt)
	found := claudeReadMark(h, mark)
	if found == nil {
		found = new(HookSessionMark{Thrash: HookThrashState{}, Gates: HookTargetGates{}})
	}
	state := *found
	if !activate && !(spec == HookSpecModeAlways) && !state.Active {
		if spec == HookSpecModeOff || quiet || state.ResumeInjected {
			return nil
		}
		found2 := hookUnfinishedBoardResumeMessage(h, root, sid)
		return claudeMarkResumed(h, mark, &state, found2)
	}
	enforced := !(spec == HookSpecModeOff) && !readOnly
	state.Active = activate || state.Active
	state.SpecEnforced = enforced || state.SpecEnforced
	state.Thrash = HookThrashState{}
	var parts []string
	if !quiet {
		if !(spec == HookSpecModeOff) && !state.ResumeInjected {
			if found3 := hookUnfinishedBoardResumeMessage(h, root, sid); found3 != nil {
				state.ResumeInjected = true
				parts = append(parts, *found3)
			}
		}
		if enforced && !state.SpecInjected {
			state.SpecInjected = true
			parts = append(parts, hookSpecRubricDirective(sid, HookHarnessKindClaude))
		}
		if activate && cqEnabled(h, root) {
			parts = append(parts, hookCodeQualityDirective())
		}
	}
	hookWriteMark(h, mark, state, true)
	if len(parts) == 0 {
		return nil
	}
	return claudeContext("UserPromptSubmit", strings.Join(parts, "\n\n"))
}

func claudeMarkResumed(h *Host, mark string, state *HookSessionMark, found2 *string) *string {
	if found2 == nil {
		return nil
	}
	state.ResumeInjected = true
	hookWriteMark(h, mark, *state, true)
	return claudeContext("UserPromptSubmit", *found2)
}
