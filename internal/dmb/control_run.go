package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type ControlRun struct {
	ID     string
	Root   string
	Target string
	Extra  []string
}

func controlArgs(args []string) (ControlRun, error) {
	opt := ControlRun{}
	i := 0
	for i < len(args) {
		arg := args[i]
		next, _ := rt.At(args, i+1)
		if arg == "--" {
			opt.Extra = slices.Clone(args[(i + 1):len(args)])
			break
		}
		if arg == "--id" && opt.ID == "" && i+1 < len(args) {
			opt.ID = next
			i += 2
		} else if arg == "--root" && opt.Root == "" && !(next == "") && !strings.HasPrefix(next, "-") {
			opt.Root = next
			i += 2
		} else if opt.Target == "" && !strings.HasPrefix(arg, "-") {
			opt.Target = arg
			i++
		} else {
			return ControlRun{}, UsageError{Message: "verify-control run: invalid option " + arg + "; pass runner arguments after --"}
		}
	}
	if !outcomeSlug(opt.ID) {
		return ControlRun{}, UsageError{Message: "verify-control run: --id must be a lowercase project slug"}
	}
	if opt.Target == "" {
		opt.Target = "check"
	}
	if opt.Target == "check" && !(len(opt.Extra) == 0) {
		return ControlRun{}, UsageError{Message: "verify-control check takes no extra arguments"}
	}
	if !ciIn([]string{"check", "outcome", "review", "workflows", "impact"}, opt.Target) {
		return ControlRun{}, UsageError{Message: "verify-control run: target must be one of check, outcome, review, workflows, impact"}
	}
	return opt, nil
}

func controlAction(target, action string, rest []string) string {
	sub := target + "-" + action
	if sub == "impact-scheduler" {
		v2 := []string{"status", "cancel", "validate-limits", "plan-jobs", "claim"}
		v, _ := rt.At(rest, 0)
		if ciIn(v2, v) {
			sub = "impact-schedule"
		}
	}
	if sub == "outcome-judge" && !ciIn(rest, "--help") && !ciIn(rest, "-h") {
		if ciIn(rest, "--reparse") {
			sub = "outcome-judge-reparse"
		} else if ciIn(rest, "--dry-run") {
			sub = "outcome-judge-preview"
		}
	}
	return sub
}

func controlTarget(h *Host, root string, id, target string, extra []string) (int32, string, string, []string) {
	if target == "check" {
		report := repoCheck(h, root, false, h.Clock.Wall().Ns/86400000000000)
		var status int32
		if report.OK {
			status = 0
		} else {
			status = 1
		}
		return status, prettyJSON(jsonx.Encode(report)) + "\n", "", []string{"dmb", "check", "--root", ".", "--json"}
	}
	if !(len(extra) == 0) {
		action := extra[0]
		if target == "impact" && impactNativeAction(extra) {
			return impactOperatorRun(h, root, id, extra)
		}
		rest := slices.Clone(extra[1:len(extra)])
		sub := controlAction(target, action, rest)
		if controlSupported(sub) && (sub != "impact-failures" || impactFailuresReadRoute(rest)) {
			cmd := []string{"dmb", "verify-control", sub, "--root", root}
			for _, arg := range rest {
				cmd = append(cmd, arg)
			}
			status, out, errValue := controlEval(h, root, sub, rest)
			return status, out, errValue, cmd
		}
	}
	if target == "impact" {
		return controlImpact(root, id, extra)
	}
	cmd := []string{"dmb", "verify-control", "help"}
	var actions string
	switch target {
	case "workflows":
		actions = "validate|check-live|refresh|report|prepare|capture|probe|collect"
	case "review":
		actions = "prepare|run|adjudicate|score|reproduce|bind-change|incremental|rereview|reliability"
	default:
		actions = "setup|run|collect|judge|selftest|replay-seal|replay|replay-isolated"
	}
	usage := "Usage: dmb verify-control run --id ID " + target + " -- <" + actions + "> [args...]\n"
	if len(extra) == 1 && ciIn([]string{"--help", "-h", "help"}, extra[0]) {
		return 0, usage, "", cmd
	}
	return 2, "", usage, cmd
}

func controlRun(h *Host, args []string) (byte, error) {
	opt, err := controlArgs(args)
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln(failure.Message)
		return 2, nil
	}
	root, err := localRepoRoot(h, opt.Root)
	if err != nil {
		return 0, err
	}
	parent := devJoin(root, ".scratch/evidence")
	dest := devJoin(parent, opt.ID)
	safe, err := boardContained(h, root, dest)
	if err != nil {
		h.Stdio.Eprintln("verify-control run: unsafe evidence dir " + dest)
		return 1, nil
	}
	if err := h.Fs.MakeDirAll(parent); err != nil {
		return 0, err
	}
	if result := rt.TryUnit(h.Fs.CreateDirMode(safe, 448)); result.Err != nil {
		errValue := result.Err.(sys.IoError)
		v, _ := h.Fs.Exists(safe)
		if v {
			h.Stdio.Eprintln("verify-control run: evidence dir " + dest + " already exists")
		} else {
			h.Stdio.Eprintln("verify-control run: failed creating evidence dir: " + gateMapError(errValue.Kind))
		}
		return 1, nil
	}
	if err := h.Fs.MakeDirAll(nativeJoin(root, ".scratch/tmp")); err != nil {
		return 0, err
	}
	code, out, errValue2, cmd := controlTarget(h, root, opt.ID, opt.Target, opt.Extra)
	if err := boardReplace(h, nativeJoin(safe, "command.json"), prettyJSON(jsonx.Encode(cmd))+"\n", 384); err != nil {
		return 0, err
	}
	if err := boardReplace(h, nativeJoin(safe, "stdout.txt"), out, 384); err != nil {
		return 0, err
	}
	if err := boardReplace(h, nativeJoin(safe, "stderr.txt"), errValue2, 384); err != nil {
		return 0, err
	}
	if err := boardReplace(h, nativeJoin(safe, "result.json"), "{\"exit\":"+strconv.Itoa(int(code))+"}\n", 384); err != nil {
		return 0, err
	}
	if err := h.Stdio.Write([]byte("{\"evidence\":" + jsonx.Encode(dest) + ",\"exit\":" + strconv.Itoa(int(code)) + "}\n")); err != nil {
		return 0, err
	}
	if code == 0 {
		return 0, nil
	}
	return byte(max(1, min(255, code))), nil
}
