package dmb

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func rulesPrint(h *Host, text string) {
	_ = h.Stdio.Write([]byte(text + "\n"))
}

func rulesRows(value jsonx.Value, key string) []jsonx.Value {
	var out []jsonx.Value
	v, _ := value.Get(key)
	if v.IsList() {
		items := v.Items()
		for i := range len(items) {
			out = append(out, items[i])
		}
	}
	return out
}

func rulesConfirm(h *Host, question string) (bool, error) {
	if !h.Stdio.IsTTY(0) {
		return false, UsageError{Message: "this asks the owner to confirm with y/N, so run it in your own terminal"}
	}
	if err := h.Stdio.Write([]byte(question + " [y/N] ")); err != nil {
		return false, nil
	}
	input := []byte(nil)
	v, _ := h.Stdio.Read(&input)
	if v == 0 {
		return false, nil
	}
	v2, _ := rt.Text(input)
	answer := rt.AsciiLower(rt.Trim(v2))
	return answer == "yes" || answer == "y", nil
}

func rulesInitCLI(h *Host, root string, accept bool) (byte, error) {
	user := rulesUser(h, root)
	state, err := rulesState(h, root, false, jsonx.Value{}, true)
	if err != nil {
		return 0, err
	}
	names := slices.Clone(state.Current.Keys())
	rt.Sort(names)
	var question string
	if user && !accept {
		rulesPrint(h, "Turning on approval for the user-level agent rules in "+root+". Nothing is approved yet: these "+strconv.Itoa(len(names))+" files will each wait for your review (`deepmodebot rules review --user`):")
		question = "Turn it on and review them next?"
	} else {
		rulesPrint(h, "Turning on rule approval in "+root+". These "+strconv.Itoa(len(names))+" rules become the approved baseline:")
		question = "Approve all of them exactly as they are now?"
	}
	for _, name := range names {
		rulesPrint(h, "  "+rulesClean(name))
	}
	v, err := rulesConfirm(h, question)
	if err != nil {
		return 0, err
	}
	if !v {
		rulesPrint(h, "Nothing changed. Fix or remove unwanted rules first, then run init again.")
		return 1, nil
	}
	if _, err := rulesInit(h, root, accept || !user); err != nil {
		return 0, err
	}
	if user {
		rulesPrint(h, "User rule approval is on. Agents can no longer change these files; review the pending ones with `deepmodebot rules review --user`.")
	} else {
		rulesPrint(h, "Rule approval is on. Commit .deepmodebot/rules/ so every clone and CI run enforces it.")
	}
	return 0, nil
}

func rulesIds(args []string) []string {
	var ids []string
	skip := false
	for _, arg := range args {
		if skip {
			skip = false
			continue
		}
		if arg == "--root" {
			skip = true
			continue
		}
		if !strings.HasPrefix(arg, "--") {
			ids = append(ids, arg)
		}
	}
	return ids
}

func rulesDecisionCLI(h *Host, root string, args []string, approve bool) (byte, error) {
	ledger, err := rulesRequire(h, root)
	if err != nil {
		return 0, err
	}
	changes, err := rulesPending(h, root, false, ledger, true, true)
	if err != nil {
		return 0, err
	}
	all := slices.Contains(args, "--all")
	if all && len(changes) == 0 {
		rulesPrint(h, "No pending rule changes.")
		return 0, nil
	}
	chosen, err := rulesSelect(changes, rulesIds(args), all)
	if err != nil {
		return 0, err
	}
	rulesWarn(h, root, ledger)
	rulesPrintChanges(h, chosen)
	var verb string
	if approve {
		verb = "Approve"
	} else {
		verb = "Reject"
	}
	v, err := rulesConfirm(h, verb+" these "+strconv.Itoa(len(chosen))+" change(s)?")
	if err != nil {
		return 0, err
	}
	if !v {
		rulesPrint(h, "Nothing changed.")
		return 1, nil
	}
	var ids []string
	for _, row := range chosen {
		ids = append(ids, boardDisplay(row, "id", ""))
	}
	applied, err := rulesDecide(h, root, ids, approve, false)
	if err != nil {
		return 0, err
	}
	var record string
	if rulesUser(h, root) {
		record = "Recorded in " + nativeJoin(root, ".deepmodebot/rules") + "."
	} else {
		record = "Commit .deepmodebot/rules/ with the rule files to record it."
	}
	if approve {
		rulesPrint(h, "Approved "+strconv.Itoa(len(applied))+" change(s). "+record)
	} else {
		rulesPrint(h, "Rejected "+strconv.Itoa(len(applied))+" change(s); the rules are back to their approved text. "+record)
	}
	return 0, nil
}

func rulesProposeCLI(h *Host, root string, args []string) (byte, error) {
	found := boardOption(args, "--item")
	if found == nil {
		return 0, UsageError{Message: "propose requires --item"}
	}
	item := *found
	found2 := boardOption(args, "--file")
	if found2 == nil {
		return 0, UsageError{Message: "propose requires --file"}
	}
	file := *found2
	found3 := boardOption(args, "--reason")
	if found3 == nil {
		return 0, UsageError{Message: "propose requires --reason"}
	}
	reason := *found3
	by := rt.Or(boardOption(args, "--by"), "agent")
	data, err := h.Fs.Read(file)
	if err != nil {
		failure := err.(sys.IoError)
		return 0, UsageError{Message: "read " + file + ": " + gateMapError(failure.Kind)}
	}
	prop, err := rulesPropose(h, root, item, data, reason, by)
	if err != nil {
		return 0, err
	}
	id := boardDisplay(prop, "id", "")
	flag := rulesScopeFlag(h, root)
	rulesPrint(h, "Proposed ["+id+"] for "+boardDisplay(prop, "item", "")+". The rule file is unchanged until the owner runs `deepmodebot rules review"+flag+"` and `deepmodebot rules approve"+flag+" "+id+"`.")
	return 0, nil
}

func rulesReport(h *Host, res jsonx.Value, json, secondary bool) byte {
	ok := mcpBool(res, "ok")
	if json && !secondary {
		rulesPrint(h, prettyJSON(jsonx.Encode(res)))
	} else if mcpBool(res, "enabled") {
		rows := rulesRows(res, "findings")
		var status string
		if ok {
			status = "OK"
		} else {
			status = "BLOCKED"
		}
		var text strings.Builder
		text.WriteString("rule-gate [" + status + "]: " + strconv.Itoa(len(rows)) + " finding(s)")
		for _, row := range rows {
			text.WriteString("\n  " + boardDisplay(row, "file", "") + " [" + boardDisplay(row, "severity", "") + ":" + boardDisplay(row, "rule", "") + "] " + boardDisplay(row, "message", "") + " -> " + boardDisplay(row, "fix", ""))
		}
		if secondary && json {
			h.Stdio.Eprintln(text.String())
		} else {
			rulesPrint(h, text.String())
		}
	} else if !secondary || !json {
		rulesPrint(h, "rule-gate [OFF]: no owner rule ledger in this repo")
	}
	if ok {
		return 0
	}
	return 1
}

func rulesSlop(h *Host, args []string, code byte) byte {
	if slices.Contains(args, "-h") || slices.Contains(args, "--help") {
		return code
	}
	root := rt.Or(boardOption(args, "--root"), ".")
	v, _ := h.Fs.Exists(rt.JoinPath(root, ledgerPath))
	if !v {
		return code
	}
	res := rulesCheck(h, rulesRoot(h, root), slices.Contains(args, "--staged"), boardOption(args, "--base"))
	result := rulesReport(h, res, slices.Contains(args, "--json"), true)
	if result == 0 {
		return code
	}
	return result
}

func rulesGuardCLI(h *Host) byte {
	data, err := h.Stdio.ReadAll(math.MaxInt)
	if err != nil {
		data = []byte(nil)
	}
	v, _ := rt.Text(data)
	req, err := jsonx.Parse(v)
	if err != nil {
		req = jsonx.Value{}
	}
	cwd := boardDisplay(req, "cwd", "")
	if cwd == "" {
		v2, err := realPath(h, ".")
		if err != nil {
			v2 = "."
		}
		cwd = v2
	}
	var paths []string
	for _, row := range rulesRows(req, "paths") {
		if found := row.AsString(); found != nil {
			paths = append(paths, *found)
		}
	}
	reason := rulesGuardCheck(h, cwd, paths, boardDisplay(req, "command", ""))
	if reason != nil {
		rulesNotifyBlocked(h, *reason, cwd)
	}
	rulesPrint(h, "{\"block\":"+strconv.FormatBool(reason != nil)+",\"reason\":"+jsonx.Encode(rt.Or(reason, ""))+"}")
	return 0
}

func rulesRun(h *Host, cmd string, args []string) (byte, error) {
	if cmd == "watch" {
		v, err := rulesWatch(h, args)
		if err != nil {
			return 0, err
		}
		return v, nil
	}
	if cmd == "guard" {
		return rulesGuardCLI(h), nil
	}
	var root string
	if slices.Contains(args, "--user") {
		root = rulesHome(h)
	} else {
		root = rulesRoot(h, rt.Or(boardOption(args, "--root"), "."))
	}
	json := slices.Contains(args, "--json")
	switch cmd {
	case "check":
		return rulesReport(h, rulesCheck(h, root, slices.Contains(args, "--staged"), boardOption(args, "--base")), json, false), nil
	case "status":
		res, err := rulesStatus(h, root)
		if err != nil {
			return 0, err
		}
		if json {
			rulesPrint(h, prettyJSON(jsonx.Encode(res)))
			return 0, nil
		}
		return rulesStatusText(h, root, res), nil
	case "review":
		ledger, err := rulesRequire(h, root)
		if err != nil {
			return 0, err
		}
		changes, err := rulesPending(h, root, false, ledger, true, true)
		if err != nil {
			return 0, err
		}
		if json {
			rulesPrint(h, prettyJSON(jsonx.Encode(changes)))
		} else {
			rulesReviewText(h, root, ledger, changes)
		}
		return 0, nil
	case "log":
		ledger2, err := rulesRequire(h, root)
		if err != nil {
			return 0, err
		}
		if json {
			v, _ := ledger2.Get("history")
			rulesPrint(h, prettyJSON(jsonx.Encode(v)))
		} else {
			rulesLogText(h, root, ledger2)
		}
		return 0, nil
	case "init":
		v, err := rulesInitCLI(h, root, slices.Contains(args, "--accept-current"))
		if err != nil {
			return 0, err
		}
		return v, nil
	case "approve", "reject":
		v2, err := rulesDecisionCLI(h, root, args, cmd == "approve")
		if err != nil {
			return 0, err
		}
		return v2, nil
	case "propose":
		v3, err := rulesProposeCLI(h, root, args)
		if err != nil {
			return 0, err
		}
		return v3, nil
	default:
		return 0, UsageError{Message: "unknown rules subcommand: " + cmd}
	}
}

func rulesCLI(h *Host, argv []string, gate bool) byte {
	var cmd string
	if gate {
		cmd = "check"
	} else {
		v, ok := rt.At(argv, 0)
		if !ok {
			v = "status"
		}
		cmd = v
	}
	var args []string
	if len(argv) == 0 || gate && argv[0] != "check" {
		args = slices.Clone(argv)
	} else {
		args = slices.Clone(argv[1:len(argv)])
	}
	v2, err := rulesRun(h, cmd, args)
	if err != nil {
		switch failure := err.(type) {
		case UsageError:
			var label string
			if cmd == "watch" {
				label = "rules-watch"
			} else {
				label = "rules"
			}
			h.Stdio.Eprintln(label + ": " + failure.Message)
			v2 = 1
		}
	}
	return v2
}
