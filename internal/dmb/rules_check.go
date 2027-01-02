package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

const ruleCheckStore string = ".deepmodebot/rules"

type RuleFinding struct {
	Severity string `json:"severity,required"`
	Rule     string `json:"rule,required"`
	File     string `json:"file,required"`
	Line     int    `json:"line"`
	Message  string `json:"message,required"`
	Fix      string `json:"fix,required"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *RuleFinding) SetDefaults() {
	v.Line = 1
}

type RuleSeverity int

const (
	RuleSeverityP0 RuleSeverity = iota
	RuleSeverityP1
	RuleSeverityP2
)

var ruleSeverityNames = [...]string{"P0", "P1", "P2"}

func (v RuleSeverity) String() string      { return "RuleSeverity." + ruleSeverityNames[v] }
func (v RuleSeverity) EnumNames() []string { return ruleSeverityNames[:] }

func rulesFinding(rule string, level RuleSeverity, file string, message, fix string) RuleFinding {
	var severity string
	switch level {
	case RuleSeverityP0:
		severity = "P0"
	case RuleSeverityP1:
		severity = "P1"
	case RuleSeverityP2:
		severity = "P2"
	}
	return RuleFinding{Severity: severity, Rule: rule, File: rulesClean(file), Message: rulesClean(message), Fix: fix, Line: 1}
}

func rulesMemoryError(message string) RuleFinding {
	return rulesFinding("rules-memory-db-error", RuleSeverityP1, ".scratch/deepmode-memory.db", message, "Retry after the memory database lock clears or inspect `.scratch/deepmode-memory.db`.")
}

func rulesCheckEnd(root string, enabled bool, findings []RuleFinding) jsonx.Value {
	var ok bool
	found := false
	for _, row := range findings {
		if row.Severity == "P0" || row.Severity == "P1" {
			ok = false
			found = true
			break
		}
	}
	if !found {
		ok = true
	}
	v, err := jsonx.Parse("{\"enabled\":" + strconv.FormatBool(enabled) + ",\"ok\":" + strconv.FormatBool(ok) + ",\"root\":" + jsonx.Encode(root) + ",\"findings\":" + jsonx.Encode(findings) + "}")
	if err != nil {
		v = jsonx.Value{}
	}
	return v
}

func rulesChangeFinding(ch jsonx.Value) RuleFinding {
	id := wsStateText(ch, "id")
	kind := wsStateText(ch, "kind")
	v, _ := ch.Get("added")
	added := rt.Or(v.AsInt(), 0)
	v2, _ := ch.Get("removed")
	removed := rt.Or(v2.AsInt(), 0)
	summary := wsStateText(ch, "summary")
	item := wsStateText(ch, "item")
	label := "[" + id + "] (" + kind + ", +" + strconv.Itoa(added) + " -" + strconv.Itoa(removed) + ") \"" + summary + "\""
	review := "Owner: `deepmodebot rules review`, then `deepmodebot rules approve <id>` or `reject <id>`."
	if kind == "proposal" {
		return rulesFinding("rules-proposal-pending", RuleSeverityP2, item, "Rule proposal "+label+" waits for the owner.", review)
	}
	if strings.HasPrefix(item, "memory:") {
		return rulesFinding("rules-memory-pending", RuleSeverityP2, item, "Unapproved memory convention "+label+" is hidden from recall.", review)
	}
	return rulesFinding("rules-unapproved", RuleSeverityP1, item, "Unapproved rule change "+label, review+" Agents never edit rule files; they run `dmb rules propose`.")
}

func rulesCheck(h *Host, start string, staged bool, base *string) jsonx.Value {
	root := rulesRoot(h, start)
	var findings []RuleFinding
	var bases []string
	if base != nil {
		if !rulesGitResolves(h, root, *base) {
			findings = append(findings, rulesFinding("rules-base-missing", RuleSeverityP0, ledgerPath, "The base `"+*base+"` does not resolve, so the ledger cannot be checked against it.", "Fetch the base branch (`git fetch origin`) or pass a commit that exists."))
		}
		bases = append(bases, *base)
	} else {
		bases = trustBases(h, root)
	}
	found := rulesRead(h, root, staged, ledgerPath)
	if found == nil {
		for _, label := range bases {
			if rulesCommitted(h, root, label) != nil {
				findings = append(findings, rulesFinding("rules-ledger-removed", RuleSeverityP0, ledgerPath, "The rule ledger exists at "+firstChars(label, 12)+" but is gone now.", "Restore it: `git checkout "+label+" -- "+ruleCheckStore+"`."))
				break
			}
		}
		return rulesCheckEnd(root, !(len(findings) == 0), findings)
	}
	restore := "Restore it: `git checkout HEAD -- " + ruleCheckStore + "`."
	if _, err := rulesSafeTarget(h, root, rulesBlobs, false); err != nil {
		failure := err.(UsageError)
		findings = append(findings, rulesFinding("rules-store-symlink", RuleSeverityP0, ruleCheckStore, failure.Message, restore))
		return rulesCheckEnd(root, true, findings)
	}
	ledger, err := rulesParse(*found)
	if err != nil {
		failure := err.(UsageError)
		findings = append(findings, rulesFinding("rules-ledger-malformed", RuleSeverityP0, ledgerPath, failure.Message, restore))
		return rulesCheckEnd(root, true, findings)
	}
	for _, label := range bases {
		if found2 := rulesProblem(ledger, rulesCommitted(h, root, label), firstChars(label, 12)); found2 != nil {
			rule, msg := (*found2).A, (*found2).B
			findings = append(findings, rulesFinding(rule, RuleSeverityP0, ledgerPath, msg, restore))
			break
		}
	}
	state, err := rulesState(h, root, staged, ledger, false)
	if err != nil {
		failure := err.(UsageError)
		findings = append(findings, rulesMemoryError(failure.Message))
		return rulesCheckEnd(root, true, findings)
	}
	approved := rulesApproved(ledger)
	items := slices.Clone(approved.Keys())
	rt.Sort(items)
	for _, item := range items {
		if strings.HasPrefix(item, "memory:") || state.Kept.Has(item) {
			continue
		}
		sha, _ := approved.Get(item)
		findings = append(findings, rulesFinding("rules-snapshot-missing", RuleSeverityP0, rulesBlobs+"/"+sha, "The approved copy of `"+item+"` is missing or altered.", restore))
	}
	links := rulesUntracked(h, root, staged)
	paths := slices.Clone(links.Keys())
	rt.Sort(paths)
	for _, rel := range paths {
		target, _ := links.Get(rel)
		findings = append(findings, rulesFinding("rules-symlink-untracked", RuleSeverityP1, rel, "`"+rel+"` links to `"+target+"`, which is not a rule path, so its content is never approved.", "Replace the link with the real file, or link it to a rule path."))
	}
	changes, err := rulesPending(h, root, staged, ledger, !staged, !staged)
	if err != nil {
		failure := err.(UsageError)
		findings = append(findings, rulesMemoryError(failure.Message))
		return rulesCheckEnd(root, true, findings)
	}
	for _, change := range changes {
		findings = append(findings, rulesChangeFinding(change))
	}
	return rulesCheckEnd(root, true, findings)
}

func rulesApprovedTimes(ledger jsonx.Value) rt.Map[string, string] {
	var last rt.Map[string, string]
	v, _ := ledger.Get("history")
	if !v.IsList() {
		return last
	}
	history := v.Items()
	for i := range len(history) {
		last = rulesApprovedEntry(last, history, i)
	}
	return last
}

func rulesApprovedEntry(last rt.Map[string, string], history []jsonx.Value, i int) rt.Map[string, string] {
	var entry jsonx.Value = history[i]
	at := wsStateText(entry, "at")
	subject := wsStateText(entry, "action")
	switch subject {
	case "approve":
		v2, _ := entry.Get("item")
		if found := v2.AsString(); found != nil {
			last.Insert(*found, at)
		}
	case "init", "reset":
		v3, _ := entry.Get("items")
		if v3.IsList() {
			items := v3.Items()
			for j := range len(items) {
				if found := items[j].AsString(); found != nil {
					last.Insert(*found, at)
				}
			}
		}
	default:
	}
	return last
}

type RuleStatusRow struct {
	Item       string   `json:"item,required"`
	State      string   `json:"state"`
	Pending    int      `json:"pending"`
	ApprovedAt string   `json:"approved_at,required"`
	Ids        []string `json:"ids"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *RuleStatusRow) SetDefaults() {
	v.State = "approved"
}

type RuleStatus struct {
	Enabled   bool            `json:"enabled"`
	Root      string          `json:"root,required"`
	Problem   string          `json:"problem,required"`
	Items     []RuleStatusRow `json:"items"`
	Pending   int             `json:"pending"`
	Proposals []jsonx.Value   `json:"proposals"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *RuleStatus) SetDefaults() {
	v.Enabled = true
}

func rulesStatusRows(ledger jsonx.Value, changes []jsonx.Value, report *RuleStatus) {
	last := rulesApprovedTimes(ledger)
	var rows rt.Map[string, RuleStatusRow]
	for _, item := range slices.Clone(rulesApproved(ledger).Keys()) {
		v, _ := last.Get(item)
		rows.Insert(item, RuleStatusRow{Item: item, ApprovedAt: v, State: "approved"})
	}
	report.Pending = len(changes)
	for _, change := range changes {
		kind := wsStateText(change, "kind")
		if kind == "proposal" {
			report.Proposals = append(report.Proposals, change)
			continue
		}
		v, _ := change.Get("item")
		found := v.AsString()
		if found == nil {
			continue
		}
		row, ok2 := rows.GetClone(*found)
		if !ok2 {
			v2, _ := last.Get(*found)
			row = RuleStatusRow{Item: *found, ApprovedAt: v2, State: "approved"}
		}
		if row.Pending == 0 {
			if kind == "new" || kind == "removed" {
				row.State = kind
			} else {
				row.State = "changed"
			}
		}
		row.Pending++
		v3, _ := change.Get("id")
		if found2 := v3.AsString(); found2 != nil {
			row.Ids = append(row.Ids, *found2)
		}
		rows.Insert(*found, row)
	}
	keys := slices.Clone(rows.Keys())
	rt.Sort(keys)
	for _, key := range keys {
		v, v2 := rows.GetClone(key)
		if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
			report.Items = append(report.Items, result.Value)
		}
	}
}

func rulesStatus(h *Host, start string) (jsonx.Value, error) {
	var root string
	if rulesUser(h, start) {
		root = rulesHome(h)
	} else {
		root = rulesRoot(h, start)
	}
	found := rulesRead(h, root, false, ledgerPath)
	if found == nil {
		for _, label := range trustBases(h, root) {
			if rulesCommitted(h, root, label) != nil {
				removed := RuleStatus{Root: root, Problem: "the committed rule ledger was deleted from the working tree", Enabled: true}
				v, err := jsonx.Parse(jsonx.Encode(removed))
				if err != nil {
					v = jsonx.Value{}
				}
				return v, nil
			}
		}
		files := rulesFiles(h, root, false)
		v, err := jsonx.Parse(`{"enabled":false,"root":` + jsonx.Encode(root) + ",\"rule_files\":" + jsonx.Encode(files) + "}")
		if err != nil {
			v = jsonx.Value{}
		}
		return v, nil
	}
	ledger, err := rulesParse(*found)
	if err != nil {
		return jsonx.Value{}, err
	}
	report := RuleStatus{Root: root, Problem: rulesWarning(h, root, ledger), Enabled: true}
	if report.Problem == "" {
		links := rulesUntracked(h, root, false)
		paths := slices.Clone(links.Keys())
		rt.Sort(paths)
		var listed []string
		for _, path := range paths {
			target, _ := links.Get(path)
			listed = append(listed, path+" -> "+target)
		}
		if !(len(listed) == 0) {
			report.Problem = "rule symlinks point outside the rule paths: " + strings.Join(listed, ", ")
		}
	}
	changes, err := rulesPending(h, root, false, ledger, true, true)
	if err != nil {
		return jsonx.Value{}, err
	}
	rulesStatusRows(ledger, changes, &report)
	v2, err := jsonx.Parse(jsonx.Encode(report))
	if err != nil {
		v2 = jsonx.Value{}
	}
	return v2, nil
}
