package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type RvOptions struct {
	Corpus   string
	Model    string
	Mode     string
	Split    string
	Only     rt.Set[string]
	Cost     float64
	Timeout  int
	Contexts string
	Out      string
}

func rvOptions(args []string) (RvOptions, error) {
	var flags rt.Map[string, string]
	var only rt.Set[string]
	i := 0
	for i < len(args) {
		key := args[i]
		value, _ := rt.At(args, i+1)
		if value == "" || strings.HasPrefix(value, "--") {
			return RvOptions{}, UsageError{Message: key + " requires a value"}
		}
		if key == "--only" {
			only.Insert(value)
		} else {
			if flags.Has(key) {
				return RvOptions{}, UsageError{Message: "duplicate " + key}
			}
			flags.Insert(key, value)
		}
		i += 2
	}
	model := rt.Or(flags.Remove("--model"), "")
	if !evalModelID(model) {
		return RvOptions{}, UsageError{Message: "--model requires an exact PROVIDER/MODEL identity"}
	}
	mode := rt.Or(flags.Remove("--mode"), "diff-only")
	split := rt.Or(flags.Remove("--split"), "calibration")
	if !ciIn([]string{"diff-only", "enriched"}, mode) || !ciIn([]string{"calibration", "holdout"}, split) {
		return RvOptions{}, UsageError{Message: "invalid --mode or --split"}
	}
	cost, _ := rt.ParseFloat(rt.Or(flags.Remove("--max-cost"), "0.25"))
	if !(cost > 0.0) || !rt.IsFinite(cost) {
		return RvOptions{}, UsageError{Message: "--max-cost must be positive and finite"}
	}
	timeout, _ := rt.ParseCount(rt.Or(flags.Remove("--timeout"), "180"))
	if timeout == 0 || timeout > 9223372036 {
		return RvOptions{}, UsageError{Message: "--timeout must be a positive representable number of seconds"}
	}
	corpus := rt.Or(flags.Remove("--corpus"), "evals/review/cases-v2.json")
	contexts := rt.Or(flags.Remove("--context-repos-dir"), "")
	out := rt.Or(flags.Remove("--out"), "")
	unknown := slices.Clone(flags.Keys())
	rt.Sort(unknown)
	if !(len(unknown) == 0) {
		return RvOptions{}, UsageError{Message: "unknown option " + unknown[0]}
	}
	return RvOptions{
		Corpus:   corpus,
		Model:    model,
		Mode:     mode,
		Split:    split,
		Only:     only,
		Cost:     cost,
		Timeout:  timeout,
		Contexts: contexts,
		Out:      out,
	}, nil
}

func rvSelect(options RvOptions, corpus jsonx.Value) ([]jsonx.Value, error) {
	var selected []jsonx.Value
	for _, item := range rulesRows(corpus, "cases") {
		if boardDisplay(item, "split", "") == options.Split && (options.Only.Len() == 0 || options.Only.Has(boardDisplay(item, "id", ""))) {
			selected = append(selected, item)
		}
	}
	if !(options.Only.Len() == 0) && options.Only.Len() != len(selected) {
		return nil, UsageError{Message: "--only includes unknown or other-split case ids"}
	}
	return selected, nil
}

func rvCheckedPath(h *Host, path, parent string) (string, error) {
	resolved := wsReal(h, path)
	v, _ := inside(h, resolved, parent)
	ok := !v
	if !ok {
		v2, _ := normCompareKey(h, resolved)
		v3, _ := normCompareKey(h, parent)
		ok = v2 == v3
	}
	if ok {
		return "", UsageError{Message: path + " must be beneath " + parent}
	}
	return resolved, nil
}
