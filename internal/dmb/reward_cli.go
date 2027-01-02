package dmb

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type RewardOptions struct {
	Root       string
	Base       string
	Staged     bool
	Primitives bool
	Scratch    bool
	Advisory   bool
	JSON       bool
	Files      []string
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *RewardOptions) SetDefaults() {
	v.Root = "."
	v.Primitives = true
	v.Scratch = true
}

func rewardArgs(args []string) (RewardOptions, error) {
	opts := RewardOptions{Root: ".", Primitives: true, Scratch: true}
	i := 0
	for i < len(args) {
		arg := args[i]
		i++
		switch arg {
		case "scan":
		case "--root", "--base":
			if i == len(args) {
				return RewardOptions{}, UsageError{Message: arg}
			}
			if arg == "--root" {
				opts.Root = args[i]
			} else {
				opts.Base = args[i]
			}
			i++
		case "--staged":
			opts.Staged = true
		case "--allow-primitives":
			opts.Primitives = false
		case "--no-scratch":
			opts.Scratch = false
		case "--advisory":
			opts.Advisory = true
		case "--json":
			opts.JSON = true
		case "--files":
			for i < len(args) && !strings.HasPrefix(args[i], "--") {
				opts.Files = append(opts.Files, args[i])
				i++
			}
		default:
			return RewardOptions{}, UsageError{Message: arg}
		}
	}
	return opts, nil
}

func rewardAddPaths(h *Host, root string, args []string, paths *rt.Set[string]) {
	for _, path := range slopGitPaths(h, root, args) {
		if !strings.HasPrefix(path, ".scratch/") && !strings.HasPrefix(path, ".worktrees/") {
			paths.Insert(path)
		}
	}
}

func rewardChanges(h *Host, opts RewardOptions, scripts []string) SlopChanges {
	root := opts.Root
	head := rt.Trim(rt.Or(quotaGit(h, root, []string{"rev-parse", "--verify", "HEAD"}), ""))
	var base string
	if opts.Staged || opts.Base == "" || strings.HasPrefix(opts.Base, "-") {
		base = head
	} else {
		base = opts.Base
	}
	files := slopExplicit(opts.Files)
	if len(opts.Files) == 0 {
		var paths rt.Set[string]
		if opts.Staged || !(base == "") {
			var against string
			if opts.Staged {
				against = "--cached"
			} else {
				against = base
			}
			rewardAddPaths(h, root, []string{"diff", against, "--name-only", "-z", "--diff-filter=ACMR"}, &paths)
		}
		if !opts.Staged {
			rewardAddPaths(h, root, []string{"ls-files", "--others", "--exclude-standard", "-z"}, &paths)
		}
		for _, path := range scripts {
			paths.Insert(path)
		}
		files = slopUnique(paths)
	}
	return slopSnapshot(h, root, opts.Staged, files, base, !(head == ""))
}

func rewardFile(h *Host, changes SlopChanges, change MovedFile, opts RewardOptions) []SlopFinding {
	rel := change.Rel
	added := slices.Clone(change.Added)
	text := rt.Or(slopSource(h, changes.Root, rel, opts.Staged, math.MaxInt), "")
	if len(added) == 0 && !(len(opts.Files) == 0) {
		for _, line := range rt.Lines(text) {
			added = append(added, SlopLine{Number: len(added) + 1, Text: line})
		}
	}
	if len(added) == 0 && len(change.Hunks) == 0 {
		return []SlopFinding{}
	}
	return rewardScan(rel, added, change.Hunks, text, opts.Primitives)
}

type RewardRow struct {
	Severity string `json:"severity,required"`
	Rule     string `json:"rule,required"`
	File     string `json:"file,required"`
	Line     int    `json:"line,required"`
	Message  string `json:"message,required"`
	Fix      string `json:"fix,required"`
}

func rewardCLI(h *Host, args []string) (byte, error) {
	v, _ := rt.At(args, 0)
	switch v {
	case "lock-contract", "record-provenance", "run-judge", "verdict", "record-judge":
		v2, err := ledgerCLI(h, args)
		if err != nil {
			return 0, err
		}
		return v2, nil
	default:
	}
	opts, err := func() (RewardOptions, error) {
		v2, err := rewardArgs(args)
		if err != nil {
			return RewardOptions{}, err
		}
		return v2, nil
	}()
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("dmb-gate reward error: unknown or forbidden argument `" + failure.Message + "` (self-reported `record-judge` is banned; use `run-judge`).")
		return 2, nil
	}
	v3, err := realPath(h, opts.Root)
	if err != nil {
		return 0, err
	}
	opts.Root = v3
	var scripts []string
	var warnings []SlopFinding
	if opts.Scratch && !opts.Staged && len(opts.Files) == 0 {
		paths, errorsValue := rewardScratch(h, opts.Root, true)
		scripts = paths
		warnings = errorsValue
	}
	changes := rewardChanges(h, opts, scripts)
	groups := rt.ParMap(h.Tasks, movedFiles(h, changes, changes.Changed), func(change MovedFile) []SlopFinding { return rewardFile(h, changes, change, opts) })
	var rows []SlopFinding
	for _, group := range groups {
		slopCollect(&rows, group)
	}
	slopCollect(&rows, rewardContracts(h, opts.Root))
	slopCollect(&rows, warnings)
	counts := gateCounts(rows)
	ok2 := counts.P0 == 0 && counts.P1 == 0
	n := len(changes.Changed)
	if opts.JSON {
		var items []RewardRow
		for _, f := range rows {
			items = append(items, RewardRow{Severity: f.Severity, Rule: f.Rule, File: f.File, Line: f.Line, Message: f.Message, Fix: f.Fix})
		}
		if err := h.Stdio.Write([]byte("{\"ok\":" + strconv.FormatBool(ok2) + `,"engine":"rust-parallel","files_checked":` + strconv.Itoa(n) + ",\"counts\":" + jsonx.Encode(counts) + ",\"findings\":" + jsonx.Encode(items) + "}\n")); err != nil {
			return 0, err
		}
	} else {
		var status string
		if ok2 {
			status = "OK"
		} else {
			status = "BLOCKED"
		}
		if err := h.Stdio.Write([]byte("dmb-gate reward [" + status + "]: " + strconv.Itoa(n) + " file(s) — P0:" + strconv.Itoa(counts.P0) + " P1:" + strconv.Itoa(counts.P1) + " P2:" + strconv.Itoa(counts.P2) + "\n")); err != nil {
			return 0, err
		}
		for _, f := range rows {
			if err := h.Stdio.Write([]byte("  " + f.File + ":" + strconv.Itoa(f.Line) + " [" + f.Severity + ":" + f.Rule + "] " + f.Message + " -> " + f.Fix + "\n")); err != nil {
				return 0, err
			}
		}
	}
	if ok2 || opts.Advisory {
		return 0, nil
	}
	return 1, nil
}
