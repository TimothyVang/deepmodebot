package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func entryCommand(stem string, args []string) string {
	v, ok := rt.At(args, 0)
	if !ok {
		if stem == "dmb-studio" {
			v = "studio"
		} else {
			v = "help"
		}
	}
	return v
}

func invokedStem(h *Host) string {
	name := rt.AsciiLower(rt.Trim(rt.Or(h.Env.Var("DMB_INVOKED_AS"), "")))
	if !(name == "") {
		return name
	}
	found := h.Env.Program()
	if found == nil {
		return "dmb"
	}
	bytesValue := *found
	parts := rt.Split(rt.Replace(rt.Lossy(bytesValue), "\\", "/"), "/")
	file := rt.AsciiLower(parts[len(parts)-1])
	if strings.HasSuffix(file, ".exe") {
		return file[:len(file)-4]
	}
	return file
}

func deepmodeHelp() string {
	return strings.Join([]string{"deepmode " + dmbVersion + " — Guarded multi-harness orchestrator CLI (backed by dmb-studio + your subscription CLIs)", "", "Quick Start:", "deepmode \"<prompt>\"                          Run a guarded turn via agy/claude/codex/omp/direct", "deepmode --route --sandbox worktree \"...\"    Attach autoroute context & isolate in git worktree", "deepmode --continue \"follow-up\"              Continue the latest thread in this repository", "deepmode --dry-run --json \"<prompt>\"         Preview harness, sandbox, thread, and route plan", "deepmode -- \"<single-word-prompt>\"           Pass a single-word prompt explicitly", "", "Lifecycle Commands:", "deepmode run [opts] <prompt>                 Explicit guarded run with streaming stderr updates", "deepmode status [thread-id] [--json]         Cockpit status: harnesses, Studio daemon, threads, gates", "deepmode attach [thread-id] [-f|--prompt ..] Inspect, follow live, or send a follow-up turn", "deepmode threads [list|show|delete] [--json] Manage local durable threads and worktrees", "deepmode cancel <thread-id> [--force-local]  Cancel an active Studio run or recover a stale thread", "", "All `dmb` commands also work under `deepmode` (e.g. `deepmode gate slop`, `deepmode start`, `deepmode setup`).", "Run `dmb --help` for the full 35+ subcommand reference.", ""}, "\n")
}

type Frontdoor int

const (
	FrontdoorHelp Frontdoor = iota
	FrontdoorCommand
	FrontdoorRun
	FrontdoorUnknown
)

var frontdoorNames = [...]string{"Help", "Command", "Run", "Unknown"}

func (v Frontdoor) String() string      { return "Frontdoor." + frontdoorNames[v] }
func (v Frontdoor) EnumNames() []string { return frontdoorNames[:] }

func frontdoor(args []string) Frontdoor {
	first, ok := rt.At(args, 0)
	if !ok {
		return FrontdoorHelp
	}
	if first == "help" || first == "-h" || first == "--help" {
		return FrontdoorHelp
	}
	commands := []string{"-V", "--version", "version", "start", "note", "prove", "compact", "watch-pr", "checkpoint", "resume", "research", "setup", "init", "gate", "sim", "rules", "spec", "spec-rubric", "quality", "codequality", "code-quality", "map", "workspace-map", "memory", "project-memory", "project-setup", "model-setup", "hook", "mcp", "net", "studio", "serve", "providers", "harnesses", "run", "status", "attach", "threads", "cancel", "autostart", "env", "autoroute", "self-grill", "grill", "prompt", "quota", "trace-audit", "lessons", "red-lessons", "tournament", "loop", "improve-loop", "plan", "e2e", "verify-proof", "proof", "gen-ui", "statechart", "relay", "live-view", "pr-agent", "diff-coverage", "pr-thread", "show-thread", "arena-tui", "github-app", "har", "scrape", "yt-meta", "yt-enrich", "trending", "pr-overlap", "sync-roadmap", "check", "eval-routing", "whitelabel", "llms-full", "media", "verify-control", "dl", "check-agy", "dev", "prebuilt", "build-native", "update", "doctor", "uninstall"}
	if slices.Contains(commands, first) {
		return FrontdoorCommand
	}
	flags := []string{"--harness", "-harness", "--model", "-model", "--sandbox", "-sandbox", "--repo", "-repo", "--root", "--thread", "--continue", "-c", "--route", "--no-route", "--force-gates", "--max-attempts", "--extra-arg", "--prompt-file", "--stream", "--no-stream", "--json", "-json", "--dry-run"}
	if first == "--" || slices.Contains(flags, rt.Split(first, "=")[0]) {
		return FrontdoorRun
	}
	if strings.HasPrefix(first, "-") {
		return FrontdoorUnknown
	}
	if len(args) > 1 || rt.Trim(first) != first || len(rt.Fields(first)) > 1 {
		return FrontdoorRun
	}
	return FrontdoorUnknown
}
