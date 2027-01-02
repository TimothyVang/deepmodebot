package dmb

import (
	"slices"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

// Match one path component at a time. Only a complete ** can span directories.
func wfArtifactMatches(pattern, path string) bool {
	parts := rt.Split(path, "/")
	state := rt.Filled[bool](len(parts)+1, false)
	state[0] = true
	for _, segment := range rt.Split(pattern, "/") {
		if segment == "**" {
			for i := range len(parts) {
				state[i+1] = state[i+1] || state[i]
			}
		} else {
			i := len(parts)
			for i > 0 {
				i--
				state[i+1] = state[i] && rulesGlobMatch(rt.Replace(segment, "\\", "/"), rt.Replace(parts[i], "\\", "/"))
			}
			state[0] = false
		}
	}
	return state[len(parts)]
}

type WfIssue struct {
	Spec     bool
	Ticket   bool
	Parent   string
	Complete bool
	Blockers rt.Set[string]
}

func wfProbeIssue(body string) WfIssue {
	var fields rt.Map[string, string]
	field := compileRule("^(Status|Labels|Parent|Blocked by):[\\t ]*(\\S.*)$")
	for _, line := range rt.Split(rt.Replace(body, "\r\n", "\n"), "\n") {
		if found := findRule(field, line, 0); found != nil {
			fields.Insert(found.Groups[1], found.Groups[2])
		}
	}
	v, _ := fields.Get("Parent")
	row := WfIssue{Parent: v, Complete: fields.Len() == 4}
	labels, _ := fields.Get("Labels")
	for _, label := range rt.Split(labels, ",") {
		if rt.Trim(label) == "spec" {
			row.Spec = true
		}
		if rt.Trim(label) == "ticket" {
			row.Ticket = true
		}
	}
	deps, _ := fields.Get("Blocked by")
	ids := compileRule(`\b\d{4}\b`)
	pos := 0
	for pos < len(deps) {
		found := findRule(ids, deps, pos)
		if found == nil {
			break
		}
		row.Blockers.Insert(deps[found.Start:found.End])
		pos = found.End
	}
	return row
}

func wfProbeGraph(rows rt.Map[string, WfIssue]) bool {
	var waiting rt.Map[string, int]
	var dependents rt.Map[string, []string]
	var ready []string
	for _, id := range slices.Clone(rows.Keys()) {
		found := rows.Lookup(id)
		if found == nil {
			return false
		}
		row := *found
		waiting.Insert(id, row.Blockers.Len())
		if row.Blockers.Len() == 0 {
			ready = append(ready, id)
		}
		for _, dep := range row.Blockers.Items() {
			found2 := dependents.Remove(dep)
			if found2 == nil {
				found2 = new([]string{})
			}
			children := *found2
			children = append(children, id)
			dependents.Insert(dep, children)
		}
	}
	resolved := 0
	for !(len(ready) == 0) {
		id2, ok := rt.Pop(&ready)
		if !ok {
			break
		}
		resolved++
		v, _ := dependents.GetClone(id2)
		for _, child := range v {
			count, ok3 := waiting.Get(child)
			if !ok3 {
				return false
			}
			waiting.Insert(child, count-1)
			if count == 1 {
				ready = append(ready, child)
			}
		}
	}
	return !(rows.Len() == 0) && resolved == rows.Len()
}

func wfPlanningChecks(h *Host, source string, hashes rt.Map[string, string], checks *rt.Map[string, bool]) error {
	id := compileRule("^(\\d{4})-")
	var rows rt.Map[string, WfIssue]
	unique := true
	names := slices.Clone(hashes.Keys())
	rt.Sort(names)
	for _, name := range names {
		if !wfArtifactMatches("docs/deepmodebot/issues/*.md", name) {
			continue
		}
		file := rt.Split(name, "/")[3]
		found := findRule(id, file, 0)
		if found == nil {
			unique = false
			continue
		}
		key := found.Groups[1]
		if rows.Lookup(key) != nil {
			unique = false
			continue
		}
		path, err := workflowInside(h, source, name)
		if err != nil {
			return err
		}
		text, err := h.Fs.ReadText(path)
		if err != nil {
			switch failure := err.(type) {
			case sys.IoError:
				return UsageError{Message: gateMapError(failure.Kind)}
			case rt.Malformed:
				return UsageError{Message: "stream did not contain valid UTF-8"}
			default:
				panic("unreachable")
			}
		}
		rows.Insert(key, wfProbeIssue(text))
	}
	wfPlanningTicketChecks(checks, rows, unique)
	checks.Insert("blockers_resolve_without_cycles", wfProbeGraph(rows))
	return nil
}

func wfPlanningTicketChecks(checks *rt.Map[string, bool], rows rt.Map[string, WfIssue], unique bool) {
	specs := 0
	tickets := 0
	parents := true
	headers := true
	for _, row := range rows.Values() {
		if !row.Complete {
			headers = false
		}
		if row.Spec {
			specs++
		}
		if !row.Ticket {
			continue
		}
		tickets++
		found := rows.Lookup(row.Parent)
		if found == nil {
			parents = false
			continue
		}
		if !found.Spec {
			parents = false
		}

	}
	checks.Insert("unique_four_digit_issue_ids", unique && !(rows.Len() == 0))
	checks.Insert("spec_and_vertical_ticket_count", specs > 0 && tickets >= 2)
	checks.Insert("required_tracker_headers", headers && !(rows.Len() == 0))
	checks.Insert("ticket_parents_resolve_to_spec", tickets > 0 && parents)
}
