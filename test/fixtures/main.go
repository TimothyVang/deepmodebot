package main

import (
	"math"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func out(h *Host, text string) {
	_ = h.Stdio.Write([]byte(text))
}

func errOf(h *Host, text string) {
	_ = h.Stdio.WriteErr([]byte(text))
}

func stdinText(h *Host) string {
	input, err := h.Stdio.ReadAll(math.MaxInt)
	if err != nil {
		return ""
	}
	return rt.Lossy(input)
}

func browser(h *Host, args []string) byte {
	if len(args) != 1 {
		return 64
	}
	if args[0] == "--fixture-probe" {
		out(h, "offline-e2e-browser-v1\n")
		return 0
	}
	if h.Env.Var("AGENT_BROWSER_FIXTURE_UNUSED") != nil || h.Env.Var("AGENT_BROWSER_DEFAULT_TIMEOUT") == nil {
		errOf(h, "unexpected recorder environment\n")
		return 65
	}
	mode := rt.Or(h.Env.Var("E2E_FIXTURE_MODE"), "")
	subject := args[0]
	switch subject {
	case "--version":
		var v string
		if mode == "old" {
			v = "agent-browser 0.42.0\n"
		} else {
			v = "agent-browser 0.43.1\n"
		}
		out(h, v)
	case "--help":
		var v2 string
		if mode == "limited" {
			v2 = "record --allowed-domains\n"
		} else {
			v2 = "record --allowed-domains --config --session --action-policy --pin-tab\n"
		}
		out(h, v2)
	default:
		return 64
	}
	return 0
}

func toolName(path string) string {
	file, _ := rt.FileNameIn(rt.HostFlavor(), path)
	if strings.HasSuffix(file, ".exe") {
		return file[:len(file)-4]
	}
	return file
}

func runAll(h *Host) byte {
	found := h.Env.Program()
	if found == nil {
		return 64
	}
	bytesValue := *found
	name := toolName(rt.Lossy(bytesValue))
	args := h.Env.Args()
	switch name {
	case "gh":
		if path := h.Env.Var("DMB_LESSON_PR_FIXTURE"); path != nil {
			return lessonPRGh(h, *path, args)
		}
		return workflowsGh(h, args)
	case "curl":
		return transport(h, args)
	case "docker":
		return docker(h, args)
	case "agent-browser":
		return browser(h, args)
	case "omp":
		if h.Env.Var("DMB_OUTCOME_FIXTURE") != nil {
			return outcome(h, args)
		}
		if strings.Contains(rt.Or(h.Env.Var("OMP_AGENT_DIR"), ""), "synthetic-review") {
			return review(h, args)
		}
		return live(h, args)
	case "claude", "agy", "codex", "dmb":
		return live(h, args)
	default:
		return 64
	}
}
