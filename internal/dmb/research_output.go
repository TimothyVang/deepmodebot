package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
)

func rhHitLine(hit jsonx.Value) string {
	var year string
	v, _ := hit.Get("year")
	if found := v.AsInt(); found != nil {
		year = strconv.Itoa(*found)
	} else {
		year = "n.d."
	}
	var cites string
	v2, _ := hit.Get("citations")
	if found2 := v2.AsInt(); found2 != nil {
		cites = " | cites:" + strconv.Itoa(*found2)
	} else {
		cites = ""
	}
	var warning string
	if mcpBool(hit, "retracted") {
		warning = " [RETRACTED]"
	} else {
		warning = ""
	}
	names := visualStrings(hit, "institutions")
	affiliations := ""
	if !(len(names) == 0) {
		var shown []string
		if len(names) > 2 {
			shown = slices.Clone(names[0:2])
		} else {
			shown = names
		}
		affiliations = " [" + strings.Join(shown, ", ") + "]"
	}
	source := boardDisplay(hit, "source", "")
	hint := boardDisplay(hit, "evidence_hint", "")
	title := boardDisplay(hit, "title", "")
	return "  [" + source + " | " + year + " | " + hint + cites + warning + "] " + title + affiliations + " — " + boardDisplay(hit, "url", "") + "\n"
}

func rhDiagnostics(out jsonx.Value) string {
	var text strings.Builder
	reason := boardDisplay(out, "route_reason", "")
	if !(reason == "") {
		text.WriteString("  Route: " + reason + "\n")
	}
	cached := cqAckNumber(out, "cache_hits")
	if cached > 0 {
		names := strings.Join(visualStrings(out, "cached_sources"), ", ")
		text.WriteString("  Cache hits: " + strconv.Itoa(cached) + " (" + names + ")\n")
	}
	count := cqAckNumber(out, "guard_quarantined")
	if count > 0 {
		text.WriteString("  Guard quarantined: " + strconv.Itoa(count) + " hit(s)\n")
		for _, row := range rulesRows(out, "quarantined_hits") {
			rules := strings.Join(visualStrings(row, "rules"), ", ")
			text.WriteString("    ! quarantined [" + boardDisplay(row, "source", "") + " " + boardDisplay(row, "id", "") + "]: " + rules + "\n")
		}
	}
	for _, warning := range visualStrings(out, "warnings") {
		text.WriteString("  ! warning: " + warning + "\n")
	}
	for _, errValue := range rulesRows(out, "source_errors") {
		text.WriteString("  ! source error [" + boardDisplay(errValue, "source", "") + "]: " + boardDisplay(errValue, "error", "") + "\n")
	}
	return text.String()
}

func rhText(out jsonx.Value) string {
	total := cqAckNumber(out, "total_hits")
	reviewed := cqAckNumber(out, "peer_reviewed_hits")
	retracted := cqAckNumber(out, "retracted_hits")
	succeeded := len(visualStrings(out, "sources_succeeded"))
	requested := len(visualStrings(out, "sources_requested"))
	var text strings.Builder
	text.WriteString("dmb-net research: " + strconv.Itoa(total) + " hit(s) (" + strconv.Itoa(reviewed) + " peer-reviewed, " + strconv.Itoa(retracted) + " retracted) from " + strconv.Itoa(succeeded) + "/" + strconv.Itoa(requested) + " sources\n")
	var names []string
	for _, row := range rulesRows(out, "resolved_universities") {
		names = append(names, boardDisplay(row, "name", ""))
	}
	if !(len(names) == 0) {
		text.WriteString("  Universities: " + strings.Join(names, ", ") + "\n")
	}
	for _, hit := range rulesRows(out, "hits") {
		text.WriteString(rhHitLine(hit))
	}
	text.WriteString(rhDiagnostics(out))
	return text.String()
}
