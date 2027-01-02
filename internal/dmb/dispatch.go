package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func studioEntry(h *Host, command string, args []string) (byte, error) {
	if command == "version" || command == "--version" || command == "-V" {
		if err := h.Stdio.Write([]byte("dmb-studio " + dmbVersion + "\n")); err != nil {
			return 0, err
		}
		return 0, nil
	}
	if ciIn([]string{"help", "--help", "-h"}, command) {
		if err := h.Stdio.Write([]byte("dmb-studio " + dmbVersion + `
Usage: dmb-studio <command> [options]
  studio [--addr HOST:PORT] [--no-open]    Start Studio
  serve [--stdio]                          Serve HTTP or MCP
  providers [list|login|apikey]            Connect providers
  harnesses [--json]                       Detect local CLIs
  run, status, attach, threads, cancel     Manage runs
  autostart [on|off|status]                Manage login startup
  env                                      Print endpoint settings
`)); err != nil {
			return 0, err
		}
		return 0, nil
	}
	if strings.HasPrefix(command, "-") {
		if slices.Contains(args, "--stdio") || slices.Contains(args, "-stdio") {
			v, err := studioMcpCLI(h, args)
			if err != nil {
				return 0, err
			}
			return v, nil
		}
		v2, err := httpCLI(h, args, true)
		if err != nil {
			return 0, err
		}
		return v2, nil
	}
	if !ciIn([]string{"serve", "studio", "providers", "harnesses", "run", "status", "attach", "threads", "cancel", "autostart", "env"}, command) {
		h.Stdio.Eprintln("dmb-studio: unknown command \"" + command + "\"")
		return 2, nil
	}
	v, err := dispatchCLI(h, command, args, true)
	if err != nil {
		return 0, err
	}
	return v, nil
}

func mcpEntry(h *Host, args []string) (byte, error) {
	sub, ok := rt.At(args, 1)
	if !ok {
		sub = "help"
	}
	switch sub {
	case "studio":
		v, err := studioMcpCLI(h, slices.Clone(args[2:len(args)]))
		if err != nil {
			return 0, err
		}
		return v, nil
	case "help", "--help", "-h":
		if err := h.Stdio.Write([]byte("Usage: dmb mcp <omp|studio> [args...]\n")); err != nil {
			return 0, err
		}
		return 0, nil
	case "omp":
		if err := ompStdio(h); err != nil {
			failure := err.(DbError)
			h.Stdio.Eprintln("deepmodebot mcp: " + failure.Message)
			return 1, nil
		}
		return 0, nil
	default:
		h.Stdio.Eprintln("deepmodebot mcp: unknown server " + jsonx.Encode(sub) + " (expected `omp` or `studio`)")
		return 2, nil
	}
}

func serveEntry(h *Host, command string, rest []string) (byte, error) {
	v, _ := rt.At(rest, 0)
	if v == "autostart" {
		v2, err := autostartCLI(h, slices.Clone(rest[1:len(rest)]), command)
		if err != nil {
			return 0, err
		}
		return v2, nil
	}
	if slices.Contains(rest, "--stdio") || slices.Contains(rest, "-stdio") {
		v2, err := studioMcpCLI(h, rest)
		if err != nil {
			return 0, err
		}
		return v2, nil
	}
	v3, err := httpCLI(h, rest, command == "studio")
	if err != nil {
		return 0, err
	}
	return v3, nil
}

func researchEntry(h *Host, rest []string) (byte, error) {
	sub, _ := rt.At(rest, 0)
	if sub == "search" {
		v, err := netResearch(h, "research", slices.Clone(rest[1:len(rest)]), true)
		if err != nil {
			return 0, err
		}
		return v, nil
	}
	if ciIn([]string{"sources", "route", "guard", "cache-stats"}, sub) {
		v, err := netCLI(h, rest)
		if err != nil {
			return 0, err
		}
		return v, nil
	}
	v2, err := gapCLI(h, rest, true)
	if err != nil {
		return 0, err
	}
	return v2, nil
}

// These tools support both "dmb dev TOOL" and "dmb TOOL".
func developerEntry(h *Host, args []string, explicit bool) (byte, error) {
	tool, _ := rt.At(args, 0)
	var tail []string
	if len(args) == 0 {
		tail = []string{}
	} else {
		tail = slices.Clone(args[1:len(args)])
	}
	switch tool {
	case "har":
		return harCLI(h, tail)
	case "scrape", "yt-meta", "yt-enrich":
		v, err := ytCLI(h, tool, tail)
		if err != nil {
			return 0, err
		}
		return v, nil
	case "dl":
		v2, err := dlCLI(h, tail)
		if err != nil {
			return 0, err
		}
		return v2, nil
	case "check-agy":
		return agyCheckCLI(h, tail), nil
	case "trending":
		v3, err := trendingCLI(h, tail)
		if err != nil {
			return 0, err
		}
		return v3, nil
	case "pr-overlap":
		v4, err := overlapCLI(h, tail)
		if err != nil {
			return 0, err
		}
		return v4, nil
	case "sync-roadmap":
		v5, err := roadmapCLI(h, tail)
		if err != nil {
			return 0, err
		}
		return v5, nil
	case "pr-thread", "show-thread", "arena-tui":
		v6, err := ptCLI(h, tool, tail)
		if err != nil {
			return 0, err
		}
		return v6, nil
	case "pr-agent":
		v7, err := prAgentCLI(h, tail)
		if err != nil {
			return 0, err
		}
		return v7, nil
	case "github-app":
		v8, err := ghbCLI(h, tail)
		if err != nil {
			return 0, err
		}
		return v8, nil
	case "verify-control":
		v9, err := controlCLI(h, tail)
		if err != nil {
			return 0, err
		}
		return v9, nil
	default:
		if explicit || ciIn([]string{"check", "eval-routing", "diff-coverage", "llms-full", "media", "whitelabel"}, tool) {
			v10, err := devCLI(h, args)
			if err != nil {
				return 0, err
			}
			return v10, nil
		}
		h.Stdio.Eprintln("Unsupported command: " + tool)
		return 2, nil
	}
}

func dispatchCLI(h *Host, command string, args []string, studio bool) (byte, error) {
	var rest []string
	if len(args) == 0 {
		rest = []string{}
	} else {
		rest = slices.Clone(args[1:len(args)])
	}
	switch command {
	case "prebuilt":
		return prebuiltCLI(h, rest), nil
	case "setup", "update", "uninstall", "doctor", "build-native":
		return installCLI(h, command, rest), nil
	case "init", "project-setup":
		v, err := projectSetupCLI(h, rest, command == "init")
		if err != nil {
			return 0, err
		}
		return v, nil
	case "model-setup":
		v2, err := modelSetupCLI(h, rest)
		if err != nil {
			return 0, err
		}
		return v2, nil
	case "relay":
		v3, err := relayCLI(h, rest)
		if err != nil {
			return 0, err
		}
		return v3, nil
	case "live-view":
		v4, err := liveViewCLI(h, rest)
		if err != nil {
			return 0, err
		}
		return v4, nil
	case "statechart":
		v5, err := chartCLI(h, rest)
		if err != nil {
			return 0, err
		}
		return v5, nil
	case "sim":
		return simCLI(h, rest), nil
	case "board":
		return jobsCLI(h, rest), nil
	case "load":
		return loadCLI(h, rest), nil
	case "work":
		return workCLI(h, rest), nil
	case "land":
		return landCLI(h, rest), nil
	case "world":
		return worldCLI(h, rest), nil
	case "footage":
		return footageCLI(h, rest), nil
	case "lessons", "red-lessons":
		v6, err := lessonsCLI(h, rest)
		if err != nil {
			return 0, err
		}
		return v6, nil
	case "rules":
		return rulesCLI(h, rest, false), nil
	case "prove":
		v7, err := proveCLI(h, rest)
		if err != nil {
			return 0, err
		}
		return v7, nil
	case "start":
		v8, err := startCLI(h, rest)
		if err != nil {
			return 0, err
		}
		return v8, nil
	case "resume", "checkpoint":
		if command == "checkpoint" && !slices.Contains(rest, "--pause") && !slices.Contains(rest, "--help") && !slices.Contains(rest, "-h") {
			v9, err := checkpointCLI(h, rest)
			if err != nil {
				return 0, err
			}
			return v9, nil
		}
		v10, err := recoverCLI(h, command, rest)
		if err != nil {
			return 0, err
		}
		return v10, nil
	case "map", "workspace-map":
		v9, err := wsCLI(h, rest)
		if err != nil {
			return 0, err
		}
		return v9, nil
	case "gate":
		v11, err := gateCLI(h, rest, false)
		if err != nil {
			return 0, err
		}
		return v11, nil
	case "mcp":
		v12, err := mcpEntry(h, args)
		if err != nil {
			return 0, err
		}
		return v12, nil
	case "serve", "studio":
		v13, err := serveEntry(h, command, rest)
		if err != nil {
			return 0, err
		}
		return v13, nil
	case "hook":
		v14, err := hookCLI(h, rest)
		if err != nil {
			return 0, err
		}
		return v14, nil
	case "plan":
		v15, err := loopPlanCLI(h, rest)
		if err != nil {
			return 0, err
		}
		return v15, nil
	case "loop", "improve-loop":
		if command == "improve-loop" {
			v17 := []string{"--help", "-h", "help"}
			v16, _ := rt.At(rest, 0)
			if !ciIn(v17, v16) {
				_ = rt.InsertAt(&rest, 0, "improve")
			}
		}
		v18, err := loopCLI(h, rest)
		if err != nil {
			return 0, err
		}
		return v18, nil
	case "e2e":
		v16, err := e2eCLI(h, rest)
		if err != nil {
			return 0, err
		}
		return v16, nil
	case "tournament":
		v17, err := tournamentCLI(h, rest)
		if err != nil {
			return 0, err
		}
		return v17, nil
	case "self-grill", "grill":
		v19, err := grillCLI(h, rest)
		if err != nil {
			return 0, err
		}
		return v19, nil
	case "autoroute":
		v20, err := autorouteCLI(h, rest)
		if err != nil {
			return 0, err
		}
		return v20, nil
	case "gen-ui":
		v21, err := genCLI(h, rest)
		if err != nil {
			return 0, err
		}
		return v21, nil
	case "prompt":
		v22, err := promptCLI(h, rest)
		if err != nil {
			return 0, err
		}
		return v22, nil
	case "quota":
		v23, err := quotaDispatch(h, rest)
		if err != nil {
			return 0, err
		}
		return v23, nil
	case "trace-audit":
		v24, err := traceAuditCLI(h, rest)
		if err != nil {
			return 0, err
		}
		return v24, nil
	case "verify-proof", "proof":
		v25, err := proofCLI(h, rest)
		if err != nil {
			return 0, err
		}
		return v25, nil
	case "dev":
		v26, err := developerEntry(h, rest, true)
		if err != nil {
			return 0, err
		}
		return v26, nil
	case "research":
		v27, err := researchEntry(h, rest)
		if err != nil {
			return 0, err
		}
		return v27, nil
	case "net":
		v28, err := netCLI(h, rest)
		if err != nil {
			return 0, err
		}
		return v28, nil
	case "version", "--version", "-V":
		v29, err := versionCLI(h)
		if err != nil {
			return 0, err
		}
		return v29, nil
	case "spec", "spec-rubric":
		v30, err := specCLI(h, rest)
		if err != nil {
			return 0, err
		}
		return v30, nil
	case "note":
		v31, err := boardNoteCLI(h, rest)
		if err != nil {
			return 0, err
		}
		return v31, nil
	case "quality", "code-quality", "codequality":
		v32, err := cqCLI(h, rest)
		if err != nil {
			return 0, err
		}
		return v32, nil
	case "memory", "project-memory":
		return memoryCLI(h, args), nil
	case "run":
		v33, err := runCLI(h, rest, studio)
		if err != nil {
			return 0, err
		}
		return v33, nil
	case "attach":
		v34, err := attachCLI(h, rest, studio)
		if err != nil {
			return 0, err
		}
		return v34, nil
	case "cancel":
		v35, err := cancelCLI(h, rest)
		if err != nil {
			return 0, err
		}
		return v35, nil
	case "status":
		v36, err := statusCLI(h, rest)
		if err != nil {
			return 0, err
		}
		return v36, nil
	case "autostart":
		v37, err := autostartCLI(h, rest, "autostart")
		if err != nil {
			return 0, err
		}
		return v37, nil
	case "env":
		v38, err := studioInfo(h, rest)
		if err != nil {
			return 0, err
		}
		return v38, nil
	case "threads":
		v39, err := threadsCLI(h, rest)
		if err != nil {
			return 0, err
		}
		return v39, nil
	case "providers":
		v40, err := providersCLI(h, rest)
		if err != nil {
			return 0, err
		}
		return v40, nil
	case "harnesses":
		v41, err := harnessesCLI(h, args)
		if err != nil {
			return 0, err
		}
		return v41, nil
	case "watch-pr":
		v42, err := watchPr(h, args)
		if err != nil {
			return 0, err
		}
		return v42, nil
	case "compact":
		if len(args) == 1 {
			v43, err := compact(h)
			if err != nil {
				return 0, err
			}
			return v43, nil
		}
		h.Stdio.Eprintln("Usage: dmb compact < log.txt (summary only; preserve the original command exit status)")
		if len(args) == 2 && args[1] == "--help" {
			return 0, nil
		}
		return 2, nil
	case "help", "-h", "--help":
		if err := h.Stdio.Write([]byte("Usage: dmb <command> [args...]\n  setup, update, doctor, uninstall, build-native  Manage the dmb installation\n  prebuilt   Stage and verify Go release artifacts\n  init, project-setup  Bootstrap a project or check its configuration\n  model-setup  Plan or configure model roles\n  gate       Run a gate (list them all with `dmb gate --help`)\n  dev        Repo tools (trending|pr-overlap|sync-roadmap|check|eval-routing|whitelabel|llms-full|media|verify-control|dl|check-agy)\n  board      Work board shared by every worktree (show|add|claim|beat|built|back|landed|park|unpark)\n  load       Traffic light for heavy commands (show|run)\n  footage    Faults over time in recorded play: freeze, black, flicker, wrong frames, silence, clipping (--good, --look)\n  work       AI workers for board jobs (--agent COMMAND)\n  land       Merge queue: tests finished board jobs together and merges the good ones (--watch)\n  world      Running copies of the app for tests: kept warm, reset and lent to one test at a time (run|show|stop)\n  sim        Record harness changes and inspect prior attempts\n  lessons    Count or search the lesson store and probe omp RPC\n  rules      Review owner approvals, proposals and pending changes\n  quality    Scan source metrics and evaluate complexity changes\n  serve, studio  Start the local Studio HTTP server\n  mcp omp|studio  Serve OMP or Studio tools over stdio\n  hook       Handle client events and check Git commands\n  plan, loop, improve-loop  Compile plans, verify goals and run improvement cycles\n  e2e        Validate scenarios, review evidence and track rehearsals\n  tournament  Compare proposals and render ranked results\n  self-grill  Review diffs, answer questions and prepare review bundles\n  autoroute  Rank playbooks, route prompts, verify decisions and assess rerouting\n  map         Sync, query and inspect workspaces or estimate task risk\n  gen-ui     Render and validate A2UI reports\n  prompt     Clarify, mask, upgrade or suggest prompts\n  quota      Plan work, save checkpoints or check provider limits\n  trace-audit  Check transcript evidence and repeated failures\n  attach     Inspect or follow a thread\n  cancel     Cancel a Studio run or recover a stale thread\n  status     Show Studio, harnesses, and threads\n  threads    List, inspect, or delete threads\n  providers  List configured providers and accounts\n  harnesses  Detect installed harnesses\n  run        Execute a task or preview with --dry-run\n  research, net  Search papers and public sources, route queries or maintain a ledger\n  relay       Serve the app automation demo over MCP or loopback HTTP\n  statechart  Analyze TLC output and render statecharts\n  verify-proof, proof  Audit proof files and track claim dependencies\n  check, eval-routing, llms-full, media  Check repository files, evaluate routing and export docs\n  whitelabel  Build or check a rebranded copy\n  scrape, yt-meta, yt-enrich  Parse and export video and channel metadata\n  dl         Inspect local model checkpoints, statistics and budgets\n  check-agy  Check Antigravity settings, plugins, and MCP configuration\n  trending, pr-overlap, sync-roadmap  Search catalogs, check claims and generate a roadmap\n  diff-coverage  Plan review batches and measure changed-line coverage\n  pr-thread, show-thread, arena-tui  View PR and issue discussions\n  pr-agent   Plan PR reviews, check reviewer identity and run sealed reviews\n  github-app  Configure GitHub Apps, manage the bot and inspect review context\n  verify-control  Check local tools, record evidence and evaluate impact\n  start      Initialize or resume a task with project context\n  prove      Verify task specs and refresh quality receipts\n  resume, checkpoint  Resume, inspect or pause a task board\n  spec      Create, update and inspect task boards\n  note      Log a task journal entry\n  memory    Project memory (init|put|recall|compact|stats|scan)\n  watch-pr  Wait for checks on a pinned GitHub PR\n  compact   Summarize a log from stdin\n  version   Print version\n")); err != nil {
			return 0, err
		}
		return 0, nil
	default:
		v43, err := developerEntry(h, args, false)
		if err != nil {
			return 0, err
		}
		return v43, nil
	}
}
