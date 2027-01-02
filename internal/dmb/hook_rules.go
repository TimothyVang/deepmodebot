package dmb

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func hookRuleDenyReason(h *Host, cwd string, paths []string, command string) *string {
	if !(rt.Trim(command) == "") {
		if found := hookSessionShellDenyReason(h, cwd, []string{}, new(command)); found != nil {
			return new(*found + " External shell/eval effects are unspecified, so use read tools while verification runs.")
		}
	}
	for _, path := range paths {
		if found := hookVerificationWriteDenyReason(h, nativeJoin(cwd, path)); found != nil {
			return new(*found)
		}
	}
	if found := rulesGuardCheck(h, cwd, paths, command); found != nil {
		rulesNotifyBlocked(h, *found, cwd)
		return new(*found)
	}
	return nil
}

func hookEvalRuleDenyReason(h *Host, cwd, code string) *string {
	if rt.Trim(code) == "" {
		return nil
	}
	if found := hookRuleDenyReason(h, cwd, []string{}, code); found != nil {
		return new(*found)
	}
	delim := "DMB_EVAL_EOF"
	index := 0
	for strings.Contains(code, delim) {
		index++
		delim = "DMB_EVAL_EOF_" + strconv.Itoa(index)
	}
	wrapped := "python <<'" + delim + "'\n" + code + "\n" + delim
	if found2 := hookRuleDenyReason(h, cwd, []string{}, wrapped); found2 != nil {
		return new(*found2)
	}
	for _, inner := range hookExtractEvalShellSnippets(code) {
		if found3 := hookRuleDenyReason(h, cwd, []string{}, inner); found3 != nil {
			return new(*found3)
		}
	}
	return nil
}

func hookTryReadShCall(code string, i int) *rt.Tuple2[string, int] {
	if i+2 >= len(code) || code[i] != 115 || code[i+1] != 104 {
		return nil
	}
	if i > 0 {
		prev := code[i-1]
		if rt.IsASCIIAlnum(prev) || prev == 95 || prev == 46 {
			return nil
		}
	}
	next := code[i+2]
	if next == 96 {
		return hookReadQuotedLiteral(code, i+2, next)
	}
	if next != 40 {
		return nil
	}
	j := i + 3
	for j < len(code) && rewardAsciiSpace(code[j]) {
		j++
	}
	if j == len(code) {
		return nil
	}
	quote := code[j]
	if quote != 34 && quote != 39 && quote != 96 {
		return nil
	}
	return hookReadQuotedLiteral(code, j, quote)
}

func hookExtractEvalShellSnippets(code string) []string {
	var out []string
	i := 0
	// Only the ASCII 's' can start a match, so byte scanning preserves UTF-8 boundaries.
	for i < len(code) {
		if found := hookTryReadShCall(code, i); found != nil {
			text, next := (*found).A, (*found).B
			out = append(out, text)
			i = next
		} else {
			i++
		}
	}
	return out
}

func hookReadQuotedLiteral(s string, start int, quote byte) *rt.Tuple2[string, int] {
	i := start + 1
	for i < len(s) {
		b := s[i]
		if b == quote {
			return new(rt.Tuple2[string, int]{A: s[start+1 : i], B: i + 1})
		}
		if b == 92 && quote != 39 {
			i++
		}
		i++
	}
	return nil
}

func hookBuildWorkspaceOverview(h *Host, cwd string, onlyIfDBExists bool) *string {
	found := wsRepo(h, cwd)
	if found == nil {
		return nil
	}
	path := wsDBPath(h, nil, false, new(*found))
	if onlyIfDBExists {
		info, err := h.Fs.Stat(path)
		if err != nil {
			return nil
		}
		if info.Kind != sys.KindFile {
			return nil
		}
	}
	opts := WsOpts{Fast: true, Offline: true, NoOrca: true, MaxBytes: 1200, Limit: 15, Depth: 2, Days: 30.0, Format: "text"}
	report, err := wsOverview(h, *found, path, opts)
	if err != nil {
		return nil
	}
	text := rt.Trim(report.OverviewText)
	if text == "" {
		return nil
	}
	return new(text)
}

func hookSliceDenyReason(h *Host, root, target string) *string {
	worker := rt.Or(h.Env.Var("DEEPMODEBOT_WORKER_ID"), "")
	if worker == "" {
		return nil
	}
	base, err := realPath(h, root)
	if err != nil {
		base = root
	}
	manifest, err := workerSlicePath(base, worker)
	if err != nil {
		return new("deepmodebot: invalid worker ID")
	}
	if !(target == "") {
		ok := hookIsWorkerSlicesPath(target)
		if !ok {
			v, err := realPath(h, target)
			if err != nil {
				v = target
			}
			ok = hookIsWorkerSlicesPath(v)
		}
		if ok {
			return new(hookWorkerSliceAntiTamperReason)
		}
	}
	v2, _ := h.Fs.Exists(manifest)
	if !v2 {
		return nil
	}
	issue, err := workerCheckWriteIssue(h, base, worker, target)
	if err != nil {
		failure := err.(UsageError)
		return new("deepmodebot cannot check the owned slice for " + worker + ": " + failure.Message)
	}
	if issue != nil {
		return new("deepmodebot: " + *issue)
	}
	return nil
}

func hookWorkerSliceShellDenyReason(h *Host, cmd string) *string {
	worker := rt.Or(h.Env.Var("DEEPMODEBOT_WORKER_ID"), "")
	if worker == "" {
		return nil
	}
	if strings.Contains(rt.AsciiLower(rt.Replace(cmd, "\\", "/")), ".scratch/slices") {
		return new(hookWorkerSliceAntiTamperReason)
	}
	return nil
}
