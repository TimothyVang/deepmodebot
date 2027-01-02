package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type CqAckTarget struct {
	Key     string
	File    string
	Name    string
	Line    int
	Metrics CqDiffMetricValues
}

func cqAckFunction(f CqFunction) CqAckTarget {
	return CqAckTarget{Key: cqKey(f), File: f.File, Name: f.Name, Line: f.Line, Metrics: cqDiffMetrics(f)}
}

func cqAckChange(change CqFunctionChange) CqAckTarget {
	return CqAckTarget{Key: change.Key, File: change.File, Name: change.Name, Line: change.Line, Metrics: change.Metrics}
}

func cqMatchSelector(selector string, items []CqAckTarget) (*CqAckTarget, error) {
	norm := rt.Replace(rt.Trim(selector), "\\", "/")
	var seen rt.Set[string]
	var keys []string
	var first *CqAckTarget
	for _, item := range items {
		if item.Key == norm {
			return new(item), nil
		}
		// The same function can be both significant and blocking.
		if item.Name == norm && seen.Insert(item.Key) {
			keys = append(keys, item.Key)
			if first == nil {
				first = new(item)
			}
		}
	}
	if len(keys) > 1 {
		return nil, DbError{Message: "ambiguous --fn " + jsonx.Encode(selector) + "; specify full key: " + strings.Join(keys, ", ")}
	}
	return first, nil
}

func cqAckTarget(selector string, diff CqDiffReport) (CqAckTarget, error) {
	var wrappers []CqAckTarget
	for _, f := range diff.NewTrivialWrappers {
		wrappers = append(wrappers, cqAckFunction(f))
	}
	v, err := cqMatchSelector(selector, wrappers)
	if err != nil {
		return CqAckTarget{}, err
	}
	if v != nil {
		return CqAckTarget{}, DbError{Message: "trivial pass-through wrapper " + jsonx.Encode(selector) + " cannot be acknowledged; inline it or extract a cohesive helper with real logic."}
	}
	var items []CqAckTarget
	for _, change := range diff.BlockingWorse {
		items = append(items, cqAckChange(change))
	}
	for _, change2 := range diff.SignificantWorse {
		items = append(items, cqAckChange(change2))
	}
	for _, f2 := range diff.BlockingOutliers {
		items = append(items, cqAckFunction(f2))
	}
	for _, f3 := range diff.AddedOutliers {
		items = append(items, cqAckFunction(f3))
	}
	v2, err := cqMatchSelector(selector, items)
	if err != nil {
		return CqAckTarget{}, err
	}
	if v2 != nil {
		return *v2, nil
	}
	var unique rt.Set[string]
	var keys []string
	for _, item := range items {
		if unique.Insert(item.Key) {
			keys = append(keys, item.Key)
		}
	}
	rt.Sort(keys)
	var hint string
	if len(keys) == 0 {
		hint = " (no regressions or outliers in current diff)"
	} else {
		hint = " (current candidates: " + strings.Join(slices.Clone(keys[0:min(8, len(keys))]), ", ") + ")"
	}
	return CqAckTarget{}, DbError{Message: "function " + jsonx.Encode(selector) + " not found in current complexity regressions/outliers" + hint}
}

func cqAckJSON(raw string) (string, error) {
	decoded, err := jsonx.Parse(raw)
	if err != nil {
		return "", DbError{Message: "serialize acks: invalid JSON"}
	}
	return prettyJSON(orderedJSON(decoded)) + "\n", nil
}

func cqSaveAck(h *Host, root string, target CqAckTarget, reason string) (CqAckEntry, error) {
	acks, tampered := cqAcks(h, root)
	if tampered {
		acks = rt.Map[string, CqAckEntry]{}
	}
	entry := CqAckEntry{
		FnKey:     target.Key,
		File:      target.File,
		Name:      target.Name,
		Line:      target.Line,
		Metrics:   target.Metrics,
		Reason:    reason,
		AckedUtc:  cqIso(h),
		AckSha256: cqAckDigest(target.Key, target.Metrics, reason),
	}
	acks.Insert(target.Key, entry)
	dir, err := cqStateDir(h, root, true)
	if err != nil {
		return CqAckEntry{}, err
	}
	path := nativeJoin(dir, "acks.json")
	if cqSymlink(h, path) {
		return CqAckEntry{}, DbError{Message: "refusing symlinked acks file: " + path}
	}
	payload, err := cqAckJSON(`{"version":1,"acks":` + jsonx.Encode(acks) + "}")
	if err != nil {
		return CqAckEntry{}, err
	}
	if err := boardReplace(h, path, payload, 384); err != nil {
		failure := err.(sys.IoError)
		return CqAckEntry{}, DbError{Message: "write acks: " + gateMapError(failure.Kind)}
	}
	return entry, nil
}

func cqAckOutput(entry CqAckEntry, json bool) (string, error) {
	if json {
		v, err := cqAckJSON(`{"ok":true,"ack":` + jsonx.Encode(entry) + "}")
		if err != nil {
			return "", err
		}
		return v, nil
	}
	m := entry.Metrics
	return "Acknowledged " + entry.FnKey + " (metrics=cognitive:" + strconv.Itoa(m.Cognitive) + ", cyclomatic:" + strconv.Itoa(m.Cyclomatic) + ", nesting:" + strconv.Itoa(m.Nesting) + ", npath:" + strconv.Itoa(m.Npath) + ", exits:" + strconv.Itoa(m.Exits) + "): " + entry.Reason + "\n", nil
}

func cqAckCLI(h *Host, opts CqOptions) (byte, error) {
	reason, err := cqValidateReason(opts.Reason)
	if err != nil {
		return 0, err
	}
	diff := cqDiff(h, opts.Root, opts.Base, opts.Staged, opts.Explicit, false)
	target, err := cqAckTarget(opts.Selector, diff)
	if err != nil {
		return 0, err
	}
	entry, err := cqSaveAck(h, opts.Root, target, reason)
	if err != nil {
		return 0, err
	}
	if _, err := cqRecord(h, opts.Root, diff, "ack", opts.Staged); err != nil {
		return 0, err
	}
	v, err := cqAckOutput(entry, opts.JSON)
	if err != nil {
		return 0, err
	}
	if err := h.Stdio.Write([]byte(v)); err != nil {
		return 0, err
	}
	return 0, nil
}
