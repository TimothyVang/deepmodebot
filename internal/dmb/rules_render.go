package dmb

import (
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func rulesScopeFlag(h *Host, root string) string {
	if rulesUser(h, root) {
		return " --user"
	}
	return ""
}

func rulesWarningText(problem string) string {
	end := len(problem)
	for end > 0 && strings.HasSuffix(problem[:end], ".") {
		end--
	}
	return "WARNING: " + ledgerPath + " cannot be trusted: " + problem[:end] + ". Restore it with `git checkout HEAD -- " + ruleCheckStore + "`."
}

func rulesWarn(h *Host, root string, ledger jsonx.Value) {
	warning := rulesWarning(h, root, ledger)
	if !(warning == "") {
		rulesPrint(h, rulesWarningText(warning))
	}
}

func rulesCountsText(row jsonx.Value) string {
	v, _ := row.Get("added")
	added := rt.Or(v.AsInt(), 0)
	v2, _ := row.Get("removed")
	removed := rt.Or(v2.AsInt(), 0)
	return "+" + strconv.Itoa(added) + " -" + strconv.Itoa(removed)
}

func rulesChangeLines(change jsonx.Value) []string {
	item := boardDisplay(change, "item", "")
	var location string
	if strings.HasPrefix(item, "memory:") {
		location = "memory convention " + item[7:len(item)]
	} else {
		location = item
	}
	kind := boardDisplay(change, "kind", "")
	var extra string
	if kind == "proposal" {
		extra = "  by " + boardDisplay(change, "by", "agent") + ": " + boardDisplay(change, "reason", "")
	} else {
		extra = ""
	}
	lines := []string{"[" + boardDisplay(change, "id", "") + "] " + rulesClean(location) + "  " + kind + "  " + rulesCountsText(change) + extra}
	v, _ := change.Get("diff")
	if v.IsList() {
		items := v.Items()
		for i := range min(40, len(items)) {
			if found := items[i].AsString(); found != nil {
				lines = append(lines, "    "+*found)
			}
		}
		if len(items) > 40 {
			lines = append(lines, "    ... "+strconv.Itoa(len(items)-40)+" more lines")
		}
	}
	return lines
}

func rulesPrintChanges(h *Host, changes []jsonx.Value) {
	for _, change := range changes {
		for _, line := range rulesChangeLines(change) {
			rulesPrint(h, line)
		}
	}
}

func rulesStatusLine(row jsonx.Value) string {
	state := boardDisplay(row, "state", "")
	label := padField(rt.AsciiUpper(state), 9)
	item := rulesClean(boardDisplay(row, "item", ""))
	at := boardDisplay(row, "approved_at", "")
	note := ""
	if state == "changed" {
		v, _ := row.Get("pending")
		n := rt.Or(v.AsInt(), 0)
		note = "  " + strconv.Itoa(n) + " unapproved change(s)"
	} else if state == "approved" && !(at == "") {
		note = "  approved " + at
	}
	return "  " + label + " " + item + note
}

func rulesStatusText(h *Host, root string, res jsonx.Value) byte {
	flag := rulesScopeFlag(h, root)
	v, _ := res.Get("enabled")
	if !rt.Equal(v.AsBool(), new(true)) {
		files := rulesRows(res, "rule_files")
		rulesPrint(h, "Rule approval is off in "+root+". Rule files agents load here ("+strconv.Itoa(len(files))+"):")
		for _, file := range files {
			if found := file.AsString(); found != nil {
				rulesPrint(h, "  "+rulesClean(*found))
			}
		}
		rulesPrint(h, "The owner turns approval on with `deepmodebot rules init"+flag+"`.")
		return 0
	}
	problem := boardDisplay(res, "problem", "")
	items := rulesRows(res, "items")
	if !(problem == "") {
		rulesPrint(h, rulesWarningText(rulesClean(problem)))
		if len(items) == 0 {
			return 1
		}
	}
	approved := 0
	for _, item := range items {
		if boardDisplay(item, "state", "") == "approved" {
			approved++
		}
	}
	v2, _ := res.Get("pending")
	pending := rt.Or(v2.AsInt(), 0)
	rulesPrint(h, "Rule ledger for "+root+": "+strconv.Itoa(approved)+" approved, "+strconv.Itoa(pending)+" pending")
	for _, row := range items {
		rulesPrint(h, rulesStatusLine(row))
	}
	for _, p := range rulesRows(res, "proposals") {
		item2 := rulesClean(boardDisplay(p, "item", ""))
		rulesPrint(h, "  PROPOSAL  "+item2+"  ["+boardDisplay(p, "id", "")+"] by "+boardDisplay(p, "by", "")+": "+boardDisplay(p, "reason", ""))
	}
	if pending > 0 {
		rulesPrint(h, "Review with `deepmodebot rules review"+flag+"`; decide with `deepmodebot rules approve"+flag+" <id>` or `reject"+flag+" <id>`.")
	}
	return 0
}

func rulesReviewText(h *Host, root string, ledger jsonx.Value, changes []jsonx.Value) {
	rulesWarn(h, root, ledger)
	if len(changes) == 0 {
		rulesPrint(h, "No pending rule changes.")
		return
	}
	rulesPrintChanges(h, changes)
	flag := rulesScopeFlag(h, root)
	rulesPrint(h, strconv.Itoa(len(changes))+" pending. Owner: `deepmodebot rules approve"+flag+" <id> ...` or `deepmodebot rules reject"+flag+" <id> ...` (`--all` for everything).")
}

func rulesLogLine(entry jsonx.Value) string {
	action := boardDisplay(entry, "action", "?")
	width := 7 + len(action) - utf8.RuneCountInString(action)
	prefixValue := boardDisplay(entry, "at", "") + "  " + padField(action, width)
	if action == "init" || action == "reset" {
		count := len(rulesRows(entry, "items"))
		return prefixValue + " baseline of " + strconv.Itoa(count) + " rule(s)"
	}
	kind := boardDisplay(entry, "kind", "")
	var by string
	if kind == "proposal" {
		by = " (proposed by " + boardDisplay(entry, "by", "agent") + ")"
	} else {
		by = ""
	}
	item := boardDisplay(entry, "item", "")
	change := boardDisplay(entry, "change", "")
	return rulesClean(prefixValue + " " + item + " [" + change + "] " + kind + " " + rulesCountsText(entry) + " " + boardDisplay(entry, "summary", "") + by)
}

func rulesLogText(h *Host, root string, ledger jsonx.Value) {
	rulesWarn(h, root, ledger)
	for _, entry := range rulesRows(ledger, "history") {
		rulesPrint(h, rulesLogLine(entry))
	}
}
