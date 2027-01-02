package dmb

import (
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// All known actions are resolved before this point. Help and argument
// errors must also work in packaged installations without an evals tree.
func controlImpact(root, id string, extra []string) (int32, string, string, []string) {
	cmd := []string{"dmb", "verify-control", "run", "--root", root, "--id", id, "impact", "--"}
	for _, arg := range extra {
		cmd = append(cmd, arg)
	}
	action, _ := rt.At(extra, 0)
	var options string
	switch action {
	case "strategy":
		options = "rank|shadow|dispatch"
	case "skills":
		options = "inspect|preview"
	case "scheduler":
		options = "prepare|run|status|cancel|validate-limits|plan-jobs|claim"
	case "failures":
		options = "summary|task|ingest|ingest-artifact|register-runner|confirm|replay|export|link-escape"
	default:
		options = ""
	}
	help := len(extra) == 1 && ciIn([]string{"help", "-h", "--help"}, action)
	prefixValue := "Usage: dmb verify-control run --id ID impact --"
	usage := prefixValue + " <plan|preflight|run|effort|report|strategy|campaign|holdout|failures|recovery|fuzz|dashboard|contracts|skills|transfer|scheduler> [args...]\n"
	if !(options == "") {
		var i int
		if action == "failures" {
			_, pos := impactFailureOption(extra, 1, "--store")
			i = pos
		} else {
			i = 1
		}
		var store string
		if action == "failures" {
			store = " [--store FILE]"
		} else {
			store = ""
		}
		usage = prefixValue + " " + action + store + " <" + options + "> [args...]\n"
		help = len(extra) == i+1 && ciIn([]string{"--help", "-h"}, extra[i])
	}
	if help {
		return 0, usage, "", cmd
	}
	return 2, "", usage, cmd
}
