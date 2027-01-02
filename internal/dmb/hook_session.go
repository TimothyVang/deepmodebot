package dmb

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type HookThrashSignal interface{ isHookThrashSignal() }

type HookThrashSignalEdit struct{ Value string }
type HookThrashSignalShell struct{ Value string }

func (HookThrashSignalEdit) isHookThrashSignal()  {}
func (HookThrashSignalShell) isHookThrashSignal() {}

func hookRecordThrashSignal(state *HookThrashState, signal HookThrashSignal) *string {
	switch kind := signal.(type) {
	case HookThrashSignalEdit:
		state.LastShellCmd = ""
		state.SameShellStreak = 0
		norm := rt.Replace(rt.Trim(kind.Value), "\\", "/")
		if norm == "" {
			return nil
		}
		key := fenceCase(norm)
		if state.LastEditTarget == key {
			state.SameFileEditStreak++
		} else {
			state.LastEditTarget = key
			state.SameFileEditStreak = 1
		}
		if state.SameFileEditStreak < 5 {
			return nil
		}
		return new("deepmodebot Deepwork anti-thrash directive: `" + norm + "` was edited " + strconv.Itoa(state.SameFileEditStreak) + " consecutive times without running a verification/test command. Pause blind edits, inspect the real failing output, and record your new hypothesis via: dmb note --pivot \"<what failed and new hypothesis>\"")
	case HookThrashSignalShell:
		norm := simWs(kind.Value)
		if norm == "" {
			return nil
		}
		if findRule(compileRule(`(?i)(?:^|[\s;&|(])(?:(?:cargo|go|npm|pnpm|yarn|bun|deno|dotnet|mvn|gradle|make|just|mix|zig|swift|flutter|dart)\s+(?:test|check|clippy|build|lint|vet|bench)\b|(?:pytest|jest|vitest|playwright|mocha|rspec|phpunit|ctest|unittest|tsc|eslint|mypy|ruff|flake8|pyright|shellcheck)\b|python3?\s+-m\s+(?:pytest|unittest|mypy)\b|py\s+-3\s+-m\s+(?:pytest|unittest|mypy)\b|dmb\s+(?:prove|verify|gate|spec\s+(?:verify|reverify-all))\b)`), norm, 0) != nil {
			state.LastEditTarget = ""
			state.SameFileEditStreak = 0
		}
		if state.LastShellCmd == norm {
			state.SameShellStreak++
		} else {
			state.LastShellCmd = norm
			state.SameShellStreak = 1
		}
		if state.SameShellStreak < 3 {
			return nil
		}
		return new("deepmodebot Deepwork anti-thrash directive: identical shell command `" + firstChars(norm, 120) + "` ran " + strconv.Itoa(state.SameShellStreak) + " consecutive times without a code edit. Stop re-running the same failing command — diagnose the root cause and record your pivot via: dmb note --pivot \"<what failed and new hypothesis>\"")
	default:
		panic("unreachable")
	}
}

func hookSpecRubricMode(h *Host, root string) HookSpecMode {
	mode := rt.AsciiLower(rt.Trim(rt.Or(h.Env.Var("DEEPMODEBOT_SPEC_RUBRIC"), "")))
	if ciIn([]string{"0", "false", "off"}, mode) {
		return HookSpecModeOff
	}
	if ciIn([]string{"1", "true", "always", "on"}, mode) {
		return HookSpecModeAlways
	}
	conf, _ := h.Fs.ReadText(nativeJoin(root, ".deepmodebot.json"))
	data, err := jsonx.Parse(conf)
	if err != nil {
		data = jsonx.Value{}
	}
	v, _ := data.Get("specRubric")
	if v.IsBool() {
		value := v.Truth()
		if value {
			return HookSpecModeAlways
		}
		return HookSpecModeOff
	}
	if mcpBool(data, "alwaysEnforceSpecRubric") {
		return HookSpecModeAlways
	}
	policy, _ := h.Fs.ReadText(nativeJoin(root, ".deepmodebot/policy.xml"))
	re := compileRule(`(?i)<spec-rubric\b[^>]*\brequired\s*=\s*["']true["']`)
	if findRule(re, policy, 0) != nil {
		return HookSpecModeAlways
	}
	return HookSpecModeSession
}

func hookInspectionPrompt(prompt string) bool {
	words := rt.AsciiLower(prompt)
	re := compileRule("[a-z0-9]+")
	pos := 0
	for pos < len(words) {
		found := findRule(re, words, pos)
		if found == nil {
			break
		}
		hit := *found
		w := hit.Groups[0]
		if pos == 0 {
			if !ciIn([]string{"what", "why", "how", "where", "when", "which", "who", "explain", "describe", "summarize", "list", "inspect", "explore"}, w) {
				return false
			}
		} else if ciIn([]string{"fix", "edit", "create", "update", "change", "implement", "rewrite", "remove", "add", "build", "install", "run", "ship", "commit", "merge", "push", "deploy", "spawn", "subagents", "delegate", "parallel"}, w) {
			return false
		}
		pos = hit.End
	}
	return pos > 0
}

func hookQuietContext(readOnly bool, mode HookSpecMode, prompt string) bool {
	return readOnly || !(mode == HookSpecModeAlways) && hookInspectionPrompt(prompt)
}

func hookSpecRubricDirective(sid string, harness HookHarnessKind) string {
	var flag string
	if sid == "" {
		flag = ""
	} else {
		flag = " --session " + sid
	}
	var slug string
	if sid == "" {
		slug = "task"
	} else {
		slug = "s-" + firstChars(sid, 12)
	}
	var host string
	switch harness {
	case HookHarnessKindAgy:
		host = "Antigravity"
	case HookHarnessKindClaude:
		host = "Claude"
	case HookHarnessKindCodex:
		host = "Codex"
	case HookHarnessKindOmp:
		host = "omp"
	}
	return "deepmodebot Spec-to-100 Rubric Gate (" + host + "). Before edits: dmb spec init --root . --slug " + slug + flag + ` --title "<goal>" --spec "S1|<spec>|cmd:<proof>". WIP up to 80 requires --gap and --next. Prove each spec with dmb prove or dmb spec verify. Reverify stale proofs after edits. Shipping requires 100. WIP commits and dmb checkpoint --pause remain available.`
}

func hookCodeQualityDirective() string {
	return "deepmodebot Code Quality Backpressure (enforced on pre-ship & Stop — no blind hard caps):\n1. After editing production functions, run `dmb gate quality diff --root .` (or `--functions <paths>`) to inspect cognitive/cyclomatic/nesting/NPath/erosion and record a fresh tree-bound receipt.\n2. Newly added trivial pass-through forwarding wrappers are hard-blocked (never hill-climb numbers or fragment functions into wrappers).\n3. Severe regressions or severe new outliers (cognitive >= 25 or nesting >= 5) block shipping & Stop until simplified OR justified via `dmb gate quality ack --root . --fn \"<file::name>\" --reason \"<concrete tradeoff>\"`."
}

func hookIsNonScratchRepoWrite(h *Host, root, target string) bool {
	found := hookRelativeToRoot(h, root, target)
	if found == nil {
		return false
	}
	rel := *found
	low := rt.AsciiLower(rel)
	return !(low == "") && low != ".scratch" && !strings.HasPrefix(low, ".scratch/")
}

func hookHasSessionBoard(h *Host, root, sid string) bool {
	return !(sid == "") && boardSession(sid) == sid && fileExists(h, nativeJoin(root, ".scratch/spec-rubric/sessions/"+sid+".json"))
}

func hookPruneOldFiles(h *Host, folder string, maxAge int) {
	if cqSymlink(h, folder) {
		return
	}
	now := h.Clock.Wall().Ns
	v, _ := h.Fs.List(folder)
	for _, entry := range v {
		if entry.Kind != sys.KindFile {
			continue
		}
		path := nativeJoin(folder, entry.Name)
		meta, err := h.Fs.Lstat(path)
		if err != nil {
			continue
		}
		if meta.Kind == sys.KindFile && meta.Modified.Ns < now-int64(maxAge)*1000000000 {
			_ = h.Fs.Remove(path)
		}
	}
}
