package dmb

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func parseQuotaArgs(args []string) (QuotaOptions, error) {
	opts := QuotaOptions{Root: "."}
	i := 0
	for i < len(args) {
		flag := args[i]
		i++
		switch flag {
		case "--sensitive":
			opts.Sensitive = true
		case "--lean":
			opts.Lean = true
		case "--merge-gate":
			opts.Merge = true
		case "--json":
			opts.AsJSON = true
		case "--root", "--size", "--mode", "--task", "--base", "--outer-harness", "--diff-lines":
			if i == len(args) {
				return QuotaOptions{}, UsageError{Message: "quota plan: " + flag + " requires a value"}
			}
			value := args[i]
			i++
			switch flag {
			case "--root":
				opts.Root = value
			case "--size":
				opts.Size = value
			case "--mode":
				opts.Mode = value
			case "--task":
				opts.Task = value
			case "--base":
				opts.Base = new(value)
			case "--outer-harness":
				opts.Outer = value
			default:
				var n string
				if strings.HasPrefix(value, "+") {
					n = value[1:len(value)]
				} else {
					n = value
				}
				v, err := rt.ParseCount(n)
				if err != nil {
					return QuotaOptions{}, UsageError{Message: "invalid --diff-lines"}
				}
				opts.Lines = v
			}
		default:
			quoted := jsonx.Encode(flag)
			return QuotaOptions{}, UsageError{Message: "quota plan: unknown arg " + quoted}
		}
	}
	return opts, nil
}

func quotaFilesystemRoot(path string, windows bool) bool {
	if path == "/" {
		return true
	}
	if !windows {
		return false
	}
	slash := rt.Replace(path, "\\", "/")
	if len(slash) == 3 && strings.HasSuffix(slash, ":/") {
		return true
	}
	if strings.HasPrefix(slash, "//") {
		parts := 0
		for _, part := range rt.Split(slash, "/") {
			if !(part == "") {
				parts++
			}
		}
		return parts <= 2
	}
	return false
}

func quotaRoot(h *Host, root string) (string, error) {
	isLink, err := func() (bool, error) {
		v, err := h.Fs.Lstat(root)
		if err != nil {
			return false, err
		}
		return v.Kind == sys.KindSymlink, nil
	}()
	if err != nil {
		switch err.(type) {
		case sys.IoError:
			isLink = false
		}
	}
	if isLink {
		return "", UsageError{Message: "project root cannot be a symlink: " + root}
	}
	resolved, err := realPath(h, root)
	if err != nil {
		resolved = root
	}
	isDir, err := func() (bool, error) {
		v2, err := h.Fs.Stat(resolved)
		if err != nil {
			return false, err
		}
		return v2.Kind == sys.KindDir, nil
	}()
	if err != nil {
		switch err.(type) {
		case sys.IoError:
			isDir = false
		}
	}
	if !isDir {
		return "", UsageError{Message: "project root does not exist: " + resolved}
	}
	key, err := normCompareKey(h, resolved)
	if err != nil {
		key = resolved
	}
	if quotaFilesystemRoot(resolved, sys.Target() == sys.Windows) {
		return "", UsageError{Message: "refusing filesystem root as project root: " + resolved}
	}
	var temp string
	if sys.Target() == sys.Windows {
		found := h.Env.Var("TMP")
		if found == nil {
			found = new(rt.Or(h.Env.Var("TEMP"), ""))
		}
		temp = *found
	} else {
		temp = rt.Or(h.Env.Var("TMPDIR"), "/tmp")
	}
	for _, dir := range []string{homeDir(h), temp, "/tmp", "/var/tmp", "/private/tmp"} {
		if dir == "" {
			continue
		}
		v3, _ := h.Fs.Exists(dir)
		if !v3 {
			continue
		}
		v4, err := normCompareKey(h, dir)
		if err != nil {
			v4 = dir
		}
		if v4 == key {
			return "", UsageError{Message: "refusing home or system temp directory as project root: " + resolved}
		}

	}
	return resolved, nil
}

func quotaOutput(plan QuotaPlan, asJSON bool) string {
	if asJSON {
		raw := jsonx.Encode(plan)
		v, err := jsonx.Pretty(raw)
		if err != nil {
			v = raw
		}
		return v
	}
	name := plan.BudgetMode
	limit := plan.MaxSubagentsPerTask
	review := plan.ReviewStrategy
	seats := plan.PanelSeats
	worktrees := plan.MaxParallelWorktrees
	return "quota_plan [" + name + "]: max_subagents=" + strconv.Itoa(limit) + " review=" + review + " panel_seats=" + strconv.Itoa(seats) + " worktrees<=" + strconv.Itoa(worktrees)
}

func quotaPlanCLI(h *Host, args []string) (byte, error) {
	opts, err := parseQuotaArgs(args)
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln(failure.Message)
		return 2, nil
	}
	v, err := quotaRoot(h, opts.Root)
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("quota plan: " + failure.Message)
		return 2, nil
	}
	opts.Root = v
	plan, err := quotaPlan(h, opts)
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("quota plan: " + failure.Message)
		return 2, nil
	}
	output := quotaOutput(plan, opts.AsJSON)
	if err := h.Stdio.Write([]byte(output + "\n")); err != nil {
		return 0, err
	}
	return 0, nil
}
