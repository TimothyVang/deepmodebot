package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func slopQuality(h *Host, changes SlopChanges, opts GateScan) ([]SlopFinding, error) {
	if len(changes.Changed) == 0 || !cqEnabled(h, opts.Root) {
		return []SlopFinding{}, nil
	}
	scope := CqOptions{Cmd: "verdict", Root: opts.Root, Staged: opts.Staged, Top: 10}
	if !(len(opts.Files) == 0) {
		scope.Explicit = slices.Clone(changes.Changed)
	} else if !opts.Staged && !(changes.Baseline == "") {
		scope.Base = new(changes.Baseline)
	}
	verdict, err := cqGateVerdict(h, scope)
	if err != nil {
		failure := err.(DbError)
		return nil, UsageError{Message: failure.Message}
	}
	if verdict.Passed {
		return []SlopFinding{}, nil
	}
	var rows []SlopFinding
	if verdict.AcksTampered {
		rows = append(rows, SlopFinding{
			Severity: "P1",
			Rule:     "code-quality-ack-tamper",
			File:     ".scratch/code-quality/acks.json",
			Line:     1,
			Message:  "Code-quality acknowledgement ledger failed integrity verification.",
			Fix:      "Remove tampered acks.json and record justifications via `dmb gate quality ack`.",
		})
	}
	for _, w := range verdict.NewTrivialWrappers {
		rows = append(rows, SlopFinding{
			Severity: "P1",
			Rule:     "code-quality-trivial-wrapper",
			File:     w.File,
			Line:     w.Line,
			Message:  "Newly added trivial pass-through forwarding wrapper `" + w.Name + "`.",
			Fix:      "Inline the pass-through wrapper or replace with cohesive domain logic (cannot be acked).",
		})
	}
	ack := "via `dmb gate quality ack --root . --fn \"<file::name>\" --reason \"<concrete tradeoff>\"`."
	for _, item := range verdict.UnackedRegressions {
		var parts []string
		for _, c := range item.Changes {
			parts = append(parts, c.Metric+" "+strconv.Itoa(c.Before)+"->"+strconv.Itoa(c.After))
		}
		deltas := strings.Join(parts, ", ")
		rows = append(rows, SlopFinding{
			Severity: "P1",
			Rule:     "code-quality-regression",
			File:     item.File,
			Line:     item.Line,
			Message:  "Unacked complexity regression in `" + item.Name + "` (" + deltas + ").",
			Fix:      "Simplify the function or justify " + ack,
		})
	}
	for _, f := range verdict.UnackedOutliers {
		rows = append(rows, SlopFinding{
			Severity: "P1",
			Rule:     "code-quality-outlier",
			File:     f.File,
			Line:     f.Line,
			Message:  "Unacked severe new complexity outlier `" + f.Name + "` (cognitive=" + strconv.Itoa(f.Cognitive) + ", nesting=" + strconv.Itoa(f.Nesting) + ").",
			Fix:      "Simplify the function or justify " + ack,
		})
	}
	for _, item2 := range verdict.StaleAcks {
		v, _ := item2.Get("file")
		file := rt.Or(v.AsString(), "")
		v2, _ := item2.Get("name")
		name := rt.Or(v2.AsString(), "")
		v3, _ := item2.Get("line")
		line := rt.Or(v3.AsInt(), 0)
		rows = append(rows, SlopFinding{
			Severity: "P1",
			Rule:     "code-quality-ack-stale",
			File:     file,
			Line:     line,
			Message:  "Acknowledged hotspot `" + name + "` worsened beyond its recorded metrics.",
			Fix:      "Simplify the function or re-justify " + ack,
		})
	}
	return rows, nil
}
