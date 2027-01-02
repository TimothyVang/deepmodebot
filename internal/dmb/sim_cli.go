package dmb

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

const simUsage string = `Usage: dmb gate sim [check|init|read|propose|record|transfer|status] [--root DIR] [OPTIONS]

  check     [--staged] [--base REF] [--files F...] [--advisory] [--json]
  init      [--force]
  read      [--role ROLE] [--format prompt|markdown|json]   (required before propose)
  propose   --files F... --what TEXT(15+ chars) --domain D --policy P
            [--problem ID | --root-cause TEXT] [--predicted ID...] [--benchmark B]
            [--round N] [--sample S] [--proposal-id ID]
  record    --proposal-id ID [--accepted | --no-accepted] [--fixed ID...] [--missed ID...]
            [--passed N --total N] [--check-cmd CMD]
  transfer  --from SIM.json [--to DEST] [--into NAME] [--domain D] [--policy P] [--mode MODE]
  status    [--json]

Flow for a harness change: read, propose (new problem: --root-cause; repeat: --problem), apply the
change, then record the outcome; check passes once every harness file has an accepted attempt.`

func simSet(opts *SimArgs, flag, value string) error {
	switch flag {
	case "--root":
		opts.Root = value
	case "--role":
		opts.Role = value
	case "--format":
		opts.Fmt = value
	case "--problem":
		opts.Problem = new(value)
	case "--root-cause":
		opts.RootCause = new(value)
	case "--what":
		opts.What = value
	case "--domain":
		opts.Domain = value
	case "--benchmark":
		opts.Benchmark = value
	case "--policy":
		opts.Policy = value
	case "--sample":
		opts.Sample = value
	case "--split":
		opts.Split = value
	case "--proposal-id", "--proposal":
		opts.ProposalID = new(value)
	case "--check-cmd":
		opts.CheckCmd = new(value)
	case "--from":
		opts.Source = new(value)
	case "--to":
		opts.Dest = new(value)
	case "--into":
		opts.Into = value
	case "--source-arm":
		opts.SourceArm = value
	case "--mode":
		opts.Mode = value
	case "--base":
		opts.Base = new(value)
	case "--round":
		v, err := rt.ParseInt(value, int64(math.MaxInt64))
		if err != nil {
			v = 1
		}
		opts.RoundNum = v
	case "--passed":
		opts.Passed = rt.Try(rt.ParseInt(value, int64(math.MaxInt64))).Option()
	case "--total":
		opts.Total = rt.Try(rt.ParseInt(value, int64(math.MaxInt64))).Option()
	default:
		return UsageError{Message: "sim: unknown argument or missing value " + flag}
	}
	return nil
}

func simFileArgs(opts *SimArgs, values []string) {
	opts.ExplicitFiles = true
	for _, value := range values {
		if opts.Cmd == "check" {
			for _, file := range rt.Split(value, ",") {
				if !(rt.Trim(file) == "") {
					opts.Files = append(opts.Files, rt.Trim(file))
				}
			}
		} else {
			opts.Files = append(opts.Files, value)
		}
	}
}

func simList(opts *SimArgs, flag string, values []string) {
	if flag == "--files" {
		simFileArgs(opts, values)
	} else if flag == "--predicted" {
		for _, value := range values {
			opts.Predicted = append(opts.Predicted, value)
		}
	} else {
		var list []string
		if flag == "--fixed" {
			found := rt.Clone(opts.Fixed)
			if found == nil {
				found = new([]string{})
			}
			list = *found
		} else {
			found := rt.Clone(opts.Missed)
			if found == nil {
				found = new([]string{})
			}
			list = *found
		}
		for _, value := range values {
			list = append(list, value)
		}
		if flag == "--fixed" {
			opts.Fixed = new(list)
		} else {
			opts.Missed = new(list)
		}
	}
}

func simCheckFlag(opts *SimArgs, flag string, last bool) (bool, error) {
	if opts.Cmd == "check" {
		if flag == "check" {
			return true, nil
		}
		if flag == "--staged" {
			opts.Staged = true
			return true, nil
		}
		if flag == "--advisory" {
			opts.Advisory = true
			return true, nil
		}
		if flag != "--files" && flag != "--json" && (last || flag != "--root" && flag != "--base") {
			return false, UsageError{Message: "dmb-gate sim: unknown argument " + jsonx.Encode(flag)}
		}
	} else if flag == "--base" || flag == "--staged" || flag == "--advisory" {
		return false, UsageError{Message: "sim: unknown argument or missing value " + flag}
	}
	return false, nil
}

func simArgs(args []string) (SimArgs, error) {
	opts := SimArgs{
		Cmd:      "check",
		Root:     ".",
		Role:     "proposer",
		Fmt:      "prompt",
		RoundNum: 1,
		Sample:   "s1",
		Split:    "evolve",
		Accepted: true,
		Mode:     "full",
	}
	switches := []string{"--force", "--json", "--accepted", "--no-accepted", "--staged", "--advisory", "--fixed", "--missed"}
	end := len(args)
	for j := 1; j < end; j++ {
		prior := args[j-1]
		if strings.HasPrefix(prior, "--") && !slices.Contains(switches, prior) && (strings.HasPrefix(args[j], "--") || args[j] == "") {
			return SimArgs{}, UsageError{Message: "sim: " + prior + " requires a value"}
		}
	}
	i := 0
	first, _ := rt.At(args, 0)
	verbs := []string{"init", "read", "propose", "record", "transfer", "status", "check"}
	if slices.Contains(verbs, first) {
		opts.Cmd = first
		i = 1
	}
	for i < len(args) {
		flag := args[i]
		i++
		v, err := simCheckFlag(&opts, flag, i == len(args))
		if err != nil {
			return SimArgs{}, err
		}
		if v {
			continue
		}
		switch flag {
		case "--json":
			opts.AsJSON = true
		case "--force":
			opts.Force = true
		case "--accepted", "--no-accepted":
			opts.Accepted = flag == "--accepted"
		case "--files", "--fixed", "--missed", "--predicted":
			start := i
			for i < len(args) && !strings.HasPrefix(args[i], "--") {
				i++
			}
			simList(&opts, flag, slices.Clone(args[start:i]))
		default:
			if i == len(args) {
				return SimArgs{}, UsageError{Message: "sim: unknown argument or missing value " + flag}
			}
			if err := simSet(&opts, flag, args[i]); err != nil {
				return SimArgs{}, err
			}
			i++
		}
	}
	return opts, nil
}

func simOutput(cmd string, v jsonx.Value) string {
	id := boardDisplay(v, "proposal_id", "")
	switch cmd {
	case "init":
		var state string
		if mcpBool(v, "created") {
			state = "created"
		} else {
			state = "exists"
		}
		return "sim init: " + boardDisplay(v, "path", "") + " (" + state + ")"
	case "propose":
		return "sim propose: " + id + " (" + boardDisplay(v, "problem_id", "new problem") + ", " + strconv.Itoa(len(rulesRows(v, "predicted"))) + " predicted)"
	case "record":
		var outcome string
		if mcpBool(v, "accepted") {
			outcome = "-> " + boardDisplay(v, "problem_id", "")
		} else {
			outcome = "rejected; SIM unchanged"
		}
		return "sim record: " + id + " " + outcome
	case "transfer":
		return "sim transfer (" + boardDisplay(v, "mode", "") + "): " + boardDisplay(v, "dest", "") + " (" + strconv.FormatInt(boardRenderScore(v, "problems"), 10) + " problems)"
	default:
		return "sim status: exists=" + strconv.FormatBool(mcpBool(v, "exists")) + " enforced=" + strconv.FormatBool(mcpBool(v, "enforced")) + " problems=" + strconv.FormatInt(boardRenderScore(v, "problems"), 10) + " attempts=" + strconv.FormatInt(boardRenderScore(v, "attempts"), 10)
	}
}

func simExecute(h *Host, opts SimArgs) error {
	if opts.Cmd == "read" {
		root, err := realPath(h, opts.Root)
		if err != nil {
			root = opts.Root
		}
		store, err := simLoadOrEmpty(h, root)
		if err != nil {
			return err
		}
		if err := simStamp(h, root, store.Sha, opts.Role); err != nil {
			return err
		}
		switch opts.Fmt {
		case "json":
			rulesPrint(h, prettyJSON(simJSON(store.Value)))
		case "markdown":
			_ = h.Stdio.Write([]byte(simMarkdown(store.Value)))
		default:
			rulesPrint(h, simPrompt(store.Value, opts.Role))
		}
		return nil
	}
	var result jsonx.Value
	switch opts.Cmd {
	case "init":
		v, err := simInit(h, opts.Root, opts.Force)
		if err != nil {
			return err
		}
		result = v
	case "propose":
		v2, err := simPropose(h, opts)
		if err != nil {
			return err
		}
		result = v2
	case "record":
		v3, err := simRecord(h, opts)
		if err != nil {
			return err
		}
		result = v3
	case "transfer":
		if opts.Source == nil {
			return UsageError{Message: "sim transfer requires --from <source sim.json>"}
		}
		v4, err := simTransfer(h, opts)
		if err != nil {
			return err
		}
		result = v4
	default:
		v5, err := simStatus(h, opts.Root)
		if err != nil {
			return err
		}
		result = v5
	}
	if opts.AsJSON {
		rulesPrint(h, prettyJSON(simJSON(result)))
	} else {
		rulesPrint(h, simOutput(opts.Cmd, result))
	}
	return nil
}

func simCheckCLI(h *Host, opts SimArgs) byte {
	root, err := realPath(h, opts.Root)
	if err != nil {
		root = opts.Root
	}
	var files *[]string
	if opts.ExplicitFiles {
		files = new(slices.Clone(opts.Files))
	} else {
		files = nil
	}
	res := simCheck(h, root, files, opts.Staged, opts.Base)
	counts := gateCounts(res.Findings)
	ok := counts.P0 == 0 && counts.P1 == 0
	if opts.AsJSON {
		var items []RewardRow
		for _, f := range res.Findings {
			items = append(items, RewardRow{Severity: f.Severity, Rule: f.Rule, File: f.File, Line: f.Line, Message: f.Message, Fix: f.Fix})
		}
		rulesPrint(h, "{\"ok\":"+strconv.FormatBool(ok)+`,"engine":"rust-parallel","enforced":`+strconv.FormatBool(res.Enforced)+`,"sim_file":"`+simRel+`","harness_files_changed":`+jsonx.Encode(res.HarnessFilesChanged)+",\"counts\":"+jsonx.Encode(counts)+",\"findings\":"+jsonx.Encode(items)+"}")
	} else {
		var state string
		if ok {
			state = "OK"
		} else {
			state = "BLOCKED"
		}
		rulesPrint(h, "dmb-gate sim ["+state+"]: enforced="+strconv.FormatBool(res.Enforced)+" harness_files="+strconv.Itoa(len(res.HarnessFilesChanged))+" P0:"+strconv.Itoa(counts.P0)+" P1:"+strconv.Itoa(counts.P1)+" P2:"+strconv.Itoa(counts.P2))
		for _, f := range res.Findings {
			rulesPrint(h, "  "+f.File+":"+strconv.Itoa(f.Line)+" ["+f.Severity+":"+f.Rule+"] "+f.Message+" -> "+f.Fix)
		}
	}
	if ok || opts.Advisory {
		return 0
	}
	return 1
}

func simCLI(h *Host, args []string) byte {
	if slices.Contains(args, "--help") || slices.Contains(args, "-h") {
		rulesPrint(h, simUsage)
		return 0
	}
	opts, err := simArgs(args)
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln(failure.Message)
		return 2
	}
	if opts.Cmd == "check" {
		return simCheckCLI(h, opts)
	}
	if err := simExecute(h, opts); err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("error: " + failure.Message)
		return 2
	}
	return 0
}
