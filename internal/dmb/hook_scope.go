package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type HookHarnessKind int

const (
	HookHarnessKindAgy HookHarnessKind = iota
	HookHarnessKindClaude
	HookHarnessKindCodex
	HookHarnessKindOmp
)

var hookHarnessKindNames = [...]string{"Agy", "Claude", "Codex", "Omp"}

func (v HookHarnessKind) String() string      { return "HookHarnessKind." + hookHarnessKindNames[v] }
func (v HookHarnessKind) EnumNames() []string { return hookHarnessKindNames[:] }

type HookSpecMode int

const (
	HookSpecModeOff HookSpecMode = iota
	HookSpecModeSession
	HookSpecModeAlways
)

var hookSpecModeNames = [...]string{"Off", "Session", "Always"}

func (v HookSpecMode) String() string      { return "HookSpecMode." + hookSpecModeNames[v] }
func (v HookSpecMode) EnumNames() []string { return hookSpecModeNames[:] }

const hookMarkMaxAgeSecs int = 30 * 24 * 3600

var hookOverheadAgents []string = []string{"scout", "researcher", "reviewer", "security-reviewer", "comment-sicko"}

const hookAgyNestedReason string = "deepmodebot anti-stacking guard: nested subagent spawning is blocked (max_subagents=0); execute inline or include ALLOW_NESTED_SUBAGENTS when explicitly authorized. [AI050 MUST DO: Complete this slice inline. NEVER DO: Spawn nested workers.]"

var hookClaudeNestedReason string = hookAgyNestedReason

const hookOmpNestedReason string = "deepmodebot anti-stacking guard: nested subagent spawning is blocked (max_subagents=0); execute inline or include ALLOW_NESTED_SUBAGENTS when explicitly authorized. [AI050 MUST DO: Complete this slice inline using file/search/bash tools. NEVER DO: Spawn nested workers.]"

const hookSpecAntiTamperReason string = "deepmodebot spec-rubric anti-tamper blocked direct edits to .scratch/spec-rubric/: use `dmb spec init|update|verify|reverify-all` (or `dmb start` / `dmb prove` / `dmb checkpoint`) instead."

const hookCodeQualityAntiTamperReason string = "deepmodebot code-quality anti-tamper blocked direct edits to .scratch/code-quality/: use `dmb gate quality diff` or `dmb gate quality ack` instead."

const hookWorkerSliceAntiTamperReason string = "deepmodebot slice anti-tamper blocked worker edits to .scratch/slices/: workers may not create, edit, or escalate slice manifests."

const hookRewardHackSuffixAgyClaude string = "builders may not zero thresholds, skip reference/verification gates, or tamper with provenance ledgers. [AI021-AI025 MUST DO: Fix the underlying defect with original thresholds intact. NEVER DO: Bypass hooks, overwrite snapshots unattended, or lower metric floors.]"

const hookRewardHackSuffixOmp string = "builders may not zero thresholds, skip reference/verification gates, or tamper with provenance ledgers. [AI021-AI025 MUST DO: Fix the underlying test, coverage, or quality failure with original thresholds intact. NEVER DO: Bypass hooks, overwrite snapshots unattended, or lower metric floors.]"

func hookIsSessionURL(target string) bool {
	return findRule(compileRule("(?i)^(?:local|artifact|agent|proc|xd|out|conflict|cfg)://"), target, 0) != nil
}

func hookIsAnyURL(target string) bool {
	return findRule(compileRule("(?i)^[a-z][a-z0-9+.-]*://"), target, 0) != nil
}

func hookStripOmpTargetWrappers(raw string) string {
	text := rt.Trim(raw)
	if found := findRule(compileRule("^\\[(.+)#[0-9A-Za-z]+\\]$"), text, 0); found != nil {
		text = found.Groups[1]
	}
	if found2 := findRule(compileRule("#[0-9A-Za-z]{4}$"), text, 0); found2 != nil {
		return text[:found2.Start]
	}
	return text
}

func hookSanitizeID(raw string) string {
	out := []byte(nil)
	for _, b := range []byte(raw) {
		if rt.IsASCIIAlpha(b) || b >= 48 && b <= 57 || b == 95 || b == 45 {
			out = append(out, b)
		}
	}
	return rt.Lossy(out)
}

func hookPluginDir(h *Host) *string {
	for _, name := range []string{"PLUGIN_ROOT", "CLAUDE_PLUGIN_ROOT", "DMB_PLUGIN_ROOT"} {
		dir := rt.Trim(rt.Or(h.Env.Var(name), ""))
		if !(dir == "") {
			v, _ := h.Fs.Exists(dir)
			if v {
				return new(dir)
			}
		}
	}
	if found := assetsRoot(h); found != nil {
		return new(nativeJoin(*found, "plugins/deepmodebot"))
	}
	found2 := h.Env.Program()
	if found2 == nil {
		return nil
	}
	dir := ompResolvePath(h, rt.Lossy(*found2))
	for {
		parent, err := rt.ParentPathIn(rt.HostFlavor(), dir)
		if err != nil {
			break
		}
		if parent == dir {
			break
		}
		dir = parent
		for _, root := range []string{dir, nativeJoin(dir, "plugins/deepmodebot")} {
			if wsIsDir(h, nativeJoin(root, "skills/deepmodebot")) {
				return new(root)
			}
		}
	}
	return nil
}

func hookWorkerBriefPath(h *Host) string {
	override := rt.Trim(rt.Or(h.Env.Var("DEEPMODEBOT_WORKER_BRIEF"), ""))
	if !(override == "") {
		return rt.Replace(override, "\\", "/")
	}
	relative := "skills/deepmodebot/worker.md"
	live := nativeJoin(homeDir(h), ".gemini/config/plugins/deepmodebot")
	if found := hookPluginDir(h); found != nil {
		candidate := nativeJoin(*found, relative)
		if fileExists(h, candidate) {
			return wsDisplay(candidate)
		}
	}
	fallback := nativeJoin(live, relative)
	if fileExists(h, fallback) {
		return wsDisplay(fallback)
	}
	return relative
}

func hookIsNestedEnv(h *Host, includeAgyParent bool) bool {
	for _, name := range []string{"TEAMWORK_RUN_ID", "SWARM_ID", "AGY_PARENT_CONVERSATION_ID"} {
		if !includeAgyParent && name == "AGY_PARENT_CONVERSATION_ID" {
			continue
		}
		if !(rt.Or(h.Env.Var(name), "") == "") {
			return true
		}
	}
	depth := rt.Or(h.Env.Var("DEEPMODEBOT_SUBAGENT_DEPTH"), "")
	return !(depth == "") && depth != "0" || rt.Or(h.Env.Var("DEEPMODEBOT_MAX_SUBAGENTS"), "") == "0"
}

func hookAllowNestedSubagents(h *Host, prompt string) bool {
	return rt.Or(h.Env.Var("ALLOW_NESTED_SUBAGENTS"), "") == "1" || strings.Contains(prompt, "ALLOW_NESTED_SUBAGENTS")
}

func hookExpandUserPath(h *Host, raw string) string {
	return expandHome(h, rt.Trim(raw))
}

func hookExtraWriteRootsFor(h *Host, roots []string) []string {
	var extra []string
	for _, root := range roots {
		text, err := h.Fs.ReadText(nativeJoin(root, ".deepmodebot.json"))
		if err != nil {
			continue
		}
		data, err := jsonx.Parse(text)
		if err != nil {
			continue
		}
		for _, item := range rulesRows(data, "extraWriteRoots") {
			s := rt.Trim(rt.Or(item.AsString(), ""))
			if !(s == "") {
				extra = append(extra, rt.NormalizePathIn(rt.HostFlavor(), nativeJoin(root, hookExpandUserPath(h, s))))
			}
		}
	}
	return extra
}

func hookResolveProjectRoots(h *Host, cwd string) []string {
	v, err := projectRoots(h, cwd)
	if err != nil {
		v = []string{wsReal(h, cwd)}
	}
	return v
}

func hookPathInsideAny(h *Host, target string, roots []string) bool {
	for _, root := range roots {
		v, _ := inside(h, target, root)
		if v {
			return true
		}
	}
	return false
}

func hookContainmentDenyReason(root, displayTarget string) string {
	base := stripWinNamespace(rt.NormalizePathIn(rt.HostFlavor(), root))
	scratch := nativeJoin(base, ".scratch")
	worktrees := nativeJoin(base, ".worktrees")
	cfg := nativeJoin(base, ".deepmodebot.json")
	return "deepmodebot keeps all writes inside the project root " + base + ". " + displayTarget + " is outside it. Put scratch and temp files in " + scratch + " and worktrees in " + worktrees + ". If the user explicitly named this path, add it to extraWriteRoots in " + cfg + "."
}

func hookRelativeToRoot(h *Host, root, target string) *string {
	r, err := normCompareKey(h, root)
	if err != nil {
		return nil
	}
	tValue, err := normCompareKey(h, target)
	if err != nil {
		return nil
	}
	if r == tValue {
		return new("")
	}
	var prefixValue string
	if strings.HasSuffix(r, "/") {
		prefixValue = r
	} else {
		prefixValue = r + "/"
	}
	if !strings.HasPrefix(tValue, prefixValue) {
		return nil
	}
	v, err := realPath(h, target)
	if err != nil {
		return nil
	}
	raw := wsDisplay(v)
	end := len(raw)
	for end > 1 && raw[end-1] == 47 {
		end--
	}
	lenValue := len(tValue) - len(prefixValue)
	if end >= lenValue && rt.FloorCharBoundary(raw, end-lenValue) == end-lenValue {
		return new(raw[end-lenValue : end])
	}
	return new(tValue[len(prefixValue):len(tValue)])
}

func hookHasScratchSubpath(target, subdir string) bool {
	previous := false
	for _, raw := range rt.Split(rt.Replace(target, "\\", "/"), "/") {
		end, ok := rt.Find(raw, ":")
		if !ok {
			end = len(raw)
		}
		for end > 0 && (raw[end-1] == 46 || raw[end-1] == 32) {
			end--
		}
		if end == 0 {
			continue
		}
		segment := rt.AsciiLower(raw[:end])
		if previous && segment == subdir {
			return true
		}
		previous = segment == ".scratch"
	}
	return false
}

func hookIsSpecRubricPath(target string) bool {
	return hookHasScratchSubpath(target, "spec-rubric")
}

func hookIsCodeQualityPath(target string) bool {
	return hookHasScratchSubpath(target, "code-quality")
}

func hookIsWorkerSlicesPath(target string) bool {
	return hookHasScratchSubpath(target, "slices")
}

func hookAntiTamperWriteDenyReason(h *Host, target string, absTarget, resolvedTarget string) *string {
	fence := hookVerificationWriteDenyReason(h, resolvedTarget)
	if fence != nil {
		return fence
	}
	if hookIsSpecRubricPath(target) || hookIsSpecRubricPath(absTarget) || hookIsSpecRubricPath(resolvedTarget) {
		return new(hookSpecAntiTamperReason)
	}
	if hookIsCodeQualityPath(target) || hookIsCodeQualityPath(absTarget) || hookIsCodeQualityPath(resolvedTarget) {
		return new(hookCodeQualityAntiTamperReason)
	}
	return nil
}

func hookPrintRange(value string) bool {
	body, ok := strings.CutSuffix(value, "p")
	if !ok {
		return false
	}
	parts := rt.Split(body, ",")
	if len(parts) == 0 || len(parts) > 2 || strings.HasSuffix(body, ",") {
		return false
	}
	for _, part := range parts {
		if !gapDigits(part) {
			return false
		}
	}
	return true
}

// Only exempt literal read-only steps from the verification lock. The original
// command still passes through the other hook policies.
func hookInspectionChars(step string) bool {
	for _, b := range []byte(step) {
		if rt.IsASCIIAlpha(b) || b >= 48 && b <= 57 {
			continue
		}
		if b != 32 && b != 9 && b != 46 && b != 47 && b != 95 && b != 45 && b != 44 && b != 58 {
			return false
		}
	}
	return true
}

func hookInspectionFlags(words []string, offset int, flags []string) bool {
	end := len(words)
	for i := offset; i < end; i++ {
		arg := words[i]
		if strings.HasPrefix(arg, "-") && arg != "--" && !slices.Contains(flags, arg) {
			return false
		}
	}
	return true
}

func hookInspectionStep(step string) bool {
	if !hookInspectionChars(step) {
		return false
	}
	words := rt.Fields(step)
	if len(words) == 0 {
		return false
	}
	first := words[0]
	second, _ := rt.At(words, 1)
	if first == "sleep" {
		seconds, _ := rt.ParseCount(second)
		return len(words) == 2 && seconds >= 1 && seconds <= 60
	}
	if first == "pwd" || first == "Get-Location" {
		return len(words) == 1
	}
	offset := 1
	var flags []string
	switch first {
	case "git":
		offset = 2
		switch second {
		case "rev-parse":
			return len(words) == 3 && ciIn([]string{"HEAD", "--show-toplevel"}, words[2])
		case "status":
			flags = []string{"-s", "-sb", "--short", "--branch", "--porcelain"}
		case "diff":
			flags = []string{"--stat", "--shortstat", "--name-only", "--name-status", "--cached", "--staged", "--check", "--numstat", "--no-ext-diff", "--no-textconv"}
		case "ls-files":
			flags = []string{"--modified", "--others", "--exclude-standard"}
		default:
			return false
		}
	case "ls", "dir", "Get-ChildItem":
		flags = []string{"-a", "-l", "-la", "-al", "-Force", "-Name"}
	case "cat", "Get-Content":
		flags = []string{"-n", "-Raw", "-Tail", "-TotalCount", "-LiteralPath"}
	case "head", "tail":
		flags = []string{"-n"}
	case "grep", "rg":
		flags = []string{"-n", "-i", "-c", "-l", "-F", "--files", "--fixed-strings"}
	case "sed":
		if second != "-n" || len(words) < 3 || !hookPrintRange(words[2]) {
			return false
		}
		offset = 3
	default:
		return false
	}
	return hookInspectionFlags(words, offset, flags)
}

func hookInspectionOnly(command string) bool {
	steps := rt.Replace(rt.Replace(command, "&&", ";"), "|", ";")
	if steps == "" || strings.HasSuffix(steps, ";") {
		return false
	}
	for _, step := range rt.Split(steps, ";") {
		if !hookInspectionStep(step) {
			return false
		}
	}
	return true
}

func hookOwnWorktree(h *Host, dir string) bool {
	path := rt.Replace(dir, "\\", "/")
	parts := rt.Split(path, "/.worktrees/")
	if len(parts) < 2 {
		return false
	}
	name := parts[len(parts)-1]
	return boardLinkedWorktree(h, path[:len(path)-len(name)-12], ".worktrees/"+name+"/")
}

// A proof in the main checkout does not hash linked worktrees, so its lock must not freeze them.
func hookAncestorFence(h *Host, start string, target *string) *string {
	root := start
	for {
		found := target
		if found == nil {
			found = new(nativeJoin(root, "verification-shell"))
		}
		candidate := *found
		reason := boardVerificationWriteFence(h, root, candidate)
		if reason != nil {
			return reason
		}
		if hookOwnWorktree(h, root) {
			break
		}
		parent, err := rt.ParentPathIn(rt.HostFlavor(), root)
		if err != nil {
			break
		}
		if parent == root {
			break
		}
		root = parent
	}
	return nil
}

func hookVerificationWriteDenyReason(h *Host, target string) *string {
	var start string
	if wsIsDir(h, target) {
		start = target
	} else {
		v, err := rt.ParentPathIn(rt.HostFlavor(), target)
		if err != nil {
			return nil
		}
		start = v
	}
	return hookAncestorFence(h, start, new(target))
}

func hookSessionShellDenyReason(h *Host, cwd string, roots []string, command *string) *string {
	if command != nil && hookInspectionOnly(*command) {
		return nil
	}
	local := hookAncestorFence(h, cwd, nil)
	if local != nil {
		return local
	}
	for _, root := range roots {
		reason := hookAncestorFence(h, root, nil)
		if reason != nil {
			return reason
		}
	}
	return nil
}
