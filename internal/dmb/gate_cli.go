package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func gateValueProblem(arg string, args, values []string, i *int) string {
	problem := "unexpected argument"
	if arg == "--files" && slices.Contains(values, arg) {
		start := *i
		for *i < len(args) && !(args[*i] == "") && !strings.HasPrefix(args[*i], "-") {
			*i++
		}
		if *i > start {
			return ""
		}
		problem = "expected at least one path after"
	} else if slices.Contains(values, arg) {
		if *i < len(args) && !(args[*i] == "") && !strings.HasPrefix(args[*i], "-") {
			*i++
			return ""
		}
		problem = "expected a value after"
	}
	return problem
}

func gateUsage(h *Host, command string, args []string, usage string, flags, values []string) (*byte, error) {
	i := 0
	var title string
	if strings.HasPrefix(command, "bench ") {
		title = "bench"
	} else {
		title = command
	}
	var positional int
	if command == "motion-diff" {
		positional = 2
	} else if ciIn([]string{"agents", "sec", "seo", "docs", "ui", "visual-gate"}, command) {
		positional = 1
	} else {
		positional = 0
	}
	help := false
	for i < len(args) {
		arg := args[i]
		i++
		if arg == "--help" || arg == "-h" {
			help = true
			continue
		}
		if slices.Contains(flags, arg) {
			continue
		}
		if command == "ui" && strings.HasPrefix(arg, "--root=") && len(arg) > 7 && arg[7] != 45 {
			continue
		}
		if positional > 0 && !(arg == "") && !strings.HasPrefix(arg, "-") {
			positional--
			continue
		}
		problem := gateValueProblem(arg, args, values, &i)
		if problem == "" {
			continue
		}
		h.Stdio.Eprintln("dmb-gate " + command + ": " + problem + " " + arg + "\nUsage: dmb gate " + title + " " + usage)
		return new(byte(2)), nil
	}
	if help {
		if err := h.Stdio.Write([]byte("Usage: dmb gate " + title + " " + usage + "\n")); err != nil {
			return nil, err
		}
		return new(byte(0)), nil
	}
	return nil, nil
}

func gateImplicitScan(argv []string, command string) bool {
	return len(argv) == 0 || strings.HasPrefix(command, "-") && command != "--help" && command != "-h"
}

func gateSpecArgs(args []string) []string {
	sub, _ := rt.At(args, 0)
	verbs := []string{"init", "add-spec", "update", "verify", "block", "reverify-all", "status", "verdict", "pause", "resume", "attach", "note", "hook-check"}
	var forwarded []string
	if !slices.Contains(verbs, sub) {
		forwarded = append(forwarded, "verdict")
	}
	for _, arg := range args {
		forwarded = append(forwarded, arg)
	}
	return forwarded
}

func gatePerfArgs(args []string, standalone bool) []string {
	if standalone {
		return slices.Clone(args)
	}
	var forwarded []string
	for _, arg := range args {
		if arg != "--advisory" {
			forwarded = append(forwarded, arg)
		}
	}
	if !slices.Contains(args, "--advisory") && !slices.Contains(args, "--fail-on-high") {
		forwarded = append(forwarded, "--fail-on-high")
	}
	return forwarded
}

func gateSecArgs(args []string, standalone bool) []string {
	forwarded := slices.Clone(args)
	if !standalone && !slices.Contains(args, "--advisory") && !slices.Contains(args, "--strict") {
		forwarded = append(forwarded, "--strict")
	}
	return forwarded
}

func gateCLI(h *Host, argv []string, standalone bool) (byte, error) {
	command, ok := rt.At(argv, 0)
	if !ok {
		command = "help"
	}
	var args []string
	if len(argv) == 0 {
		args = []string{}
	} else {
		args = slices.Clone(argv[1:len(argv)])
	}
	if standalone && ciIn([]string{"--version", "-V"}, command) {
		if err := h.Stdio.Write([]byte("dmb-gate " + dmbVersion + "\n")); err != nil {
			return 0, err
		}
		return 0, nil
	}
	if !standalone && command == "rules" {
		return rulesCLI(h, args, true), nil
	}
	if !standalone && command == "slop" {
		v, err := gateScanCLI(h, args, false)
		if err != nil {
			return 0, err
		}
		return rulesSlop(h, args, v), nil
	}
	if !standalone && ciIn([]string{"spec", "spec-rubric"}, command) {
		v2, err := specCLI(h, gateSpecArgs(args))
		if err != nil {
			return 0, err
		}
		return v2, nil
	}
	if gateImplicitScan(argv, command) {
		if standalone {
			v3, err := gateScanCLI(h, argv, false)
			if err != nil {
				return 0, err
			}
			return v3, nil
		}
		v4, err := gateScanCLI(h, argv, false)
		if err != nil {
			return 0, err
		}
		return rulesSlop(h, argv, v4), nil
	}
	switch command {
	case "motion-diff":
		v3, err := motionDiffCLI(h, args)
		if err != nil {
			return 0, err
		}
		return v3, nil
	case "taste-init":
		v5, err := tasteCLI(h, args)
		if err != nil {
			return 0, err
		}
		return v5, nil
	case "visual-gate":
		v6, err := visualCLI(h, args)
		if err != nil {
			return 0, err
		}
		return v6, nil
	case "ui":
		v7, err := uiCLI(h, args)
		if err != nil {
			return 0, err
		}
		return v7, nil
	case "gap":
		v8, err := gapCLI(h, args, false)
		if err != nil {
			return 0, err
		}
		return v8, nil
	case "bench":
		v9, err := benchCLI(h, args)
		if err != nil {
			return 0, err
		}
		return v9, nil
	case "mutate":
		v10, err := mutateCLI(h, args)
		if err != nil {
			return 0, err
		}
		return v10, nil
	case "worker":
		return workerCLI(h, args), nil
	case "arena":
		v11, err := arenaCLI(h, args)
		if err != nil {
			return 0, err
		}
		return v11, nil
	case "f2p":
		return f2pCLI(h, args), nil
	case "ci":
		return ciCLI(h, args), nil
	case "sim":
		return simCLI(h, args), nil
	case "quality", "codequality", "code-quality":
		v12, err := cqCLI(h, args)
		if err != nil {
			return 0, err
		}
		return v12, nil
	case "docs":
		v13, err := docsCLI(h, args)
		if err != nil {
			return 0, err
		}
		return v13, nil
	case "sec":
		v14, err := secCLI(h, gateSecArgs(args, standalone))
		if err != nil {
			return 0, err
		}
		return v14, nil
	case "seo":
		v15, err := seoCLI(h, args)
		if err != nil {
			return 0, err
		}
		return v15, nil
	case "agents":
		v16, err := agentsCLI(h, args)
		if err != nil {
			return 0, err
		}
		return v16, nil
	case "structure":
		v17, err := structureCLI(h, args)
		if err != nil {
			return 0, err
		}
		return v17, nil
	case "motion":
		v18, err := motionCLI(h, args)
		if err != nil {
			return 0, err
		}
		return v18, nil
	case "perf":
		v19, err := perfCLI(h, gatePerfArgs(args, standalone))
		if err != nil {
			return 0, err
		}
		return v19, nil
	case "reward":
		v20, err := rewardCLI(h, args)
		if err != nil {
			return 0, err
		}
		return v20, nil
	case "guardrails", "slop":
		v21, err := gateScanCLI(h, args, command == "guardrails")
		if err != nil {
			return 0, err
		}
		return v21, nil
	case "skill-check":
		v22, err := gateSkills(h, args)
		if err != nil {
			return 0, err
		}
		return v22, nil
	case "cleanup":
		v23, err := gateUsage(h, command, args, "[--root DIR] [--dry-run | --apply] [--json]", []string{"--dry-run", "--apply", "--json"}, []string{"--root"})
		if err != nil {
			return 0, err
		}
		if v23 != nil {
			return *v23, nil
		}
		v24, err := gateCleanup(h, args)
		if err != nil {
			return 0, err
		}
		return v24, nil
	case "guard":
		v25, err := gateUsage(h, command, args, "[--root DIR] [--path TARGET]", []string{}, []string{"--root", "--path"})
		if err != nil {
			return 0, err
		}
		if v25 != nil {
			return *v25, nil
		}
		return gateGuard(h, args), nil
	case "map":
		v26, err := gateUsage(h, command, args, "[--root DIR] [--out FILE] [--json]", []string{"--json"}, []string{"--root", "--out"})
		if err != nil {
			return 0, err
		}
		if v26 != nil {
			return *v26, nil
		}
		v27, err := gateMap(h, args)
		if err != nil {
			return 0, err
		}
		return v27, nil
	case "help", "--help", "-h":
		if err := h.Stdio.Write([]byte(gateHelp())); err != nil {
			return 0, err
		}
		return 0, nil
	default:
		h.Stdio.Eprintln("dmb-gate: unknown subcommand `" + command + "` (run `dmb-gate --help` for usage)")
		return 2, nil
	}
}
