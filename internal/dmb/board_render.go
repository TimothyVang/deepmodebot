package dmb

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func boardDisplay(value jsonx.Value, key, fallback string) string {
	v, _ := value.Get(key)
	return rt.Or(v.AsString(), fallback)
}

func boardRenderScore(spec jsonx.Value, key string) int64 {
	v, _ := spec.Get(key)
	return rt.Or(v.AsInt64(), 0)
}

func boardProgress(state jsonx.Value) string {
	v, _ := state.Get("verified_fresh")
	fresh := rt.Or(v.AsInt(), 0)
	v2, _ := state.Get("total")
	total := rt.Or(v2.AsInt(), 0)
	return strconv.Itoa(fresh) + "/" + strconv.Itoa(total)
}

func boardDisplayAverage(state jsonx.Value) string {
	v, _ := state.Get("avg_score")
	return rewardMetricText(rt.Or(v.AsFloat(), 0.0))
}

func boardSpecRow(spec jsonx.Value) string {
	id := boardDisplay(spec, "id", "")
	title := rt.Replace(boardDisplay(spec, "title", ""), "|", " ")
	stale := mcpBool(spec, "stale")
	var score string
	if stale {
		score = strconv.FormatInt(boardRenderScore(spec, "score"), 10) + "*"
	} else {
		score = strconv.FormatInt(boardRenderScore(spec, "effective_score"), 10)
	}
	var status string
	if mcpBool(spec, "tampered") {
		status = "TAMPERED"
	} else if stale {
		status = "STALE"
	} else {
		status = boardDisplay(spec, "status", "open")
	}
	raw := boardDisplay(spec, "gap_to_100", "")
	var gap string
	if raw == "" {
		gap = "DONE (verified)"
	} else {
		gap = rt.Replace(raw, "|", "\\|")
	}
	kind := boardDisplay(spec, "proof_kind", "cmd")
	command := boardDisplay(spec, "proof_cmd", "")
	proof := rt.Replace("`"+kind+":"+command+"`", "|", "\\|")
	return "| **" + id + "**: " + title + " | " + score + "/100 | " + status + " | " + gap + " | " + proof + " |"
}

func boardMarkdown(state jsonx.Value) string {
	title := boardDisplay(state, "title", "")
	slug := boardDisplay(state, "slug", "")
	verdict := boardDisplay(state, "verdict", "")
	size := boardDisplay(state, "size", "M")
	tree := firstChars(boardDisplay(state, "current_tree_sha", ""), 12)
	lines := []string{"# Spec-to-100 Scoreboard: " + title + " (`" + slug + "`)", "", "- Verdict: `" + verdict + "` (" + boardProgress(state) + " specs at 100% fresh, avg " + boardDisplayAverage(state) + "/100)", "- Size: `" + size + "` | Tree: `" + tree + "`"}
	if mcpBool(state, "paused") {
		reason := boardDisplay(state, "pause_reason", "")
		var why string
		if reason == "" {
			why = "paused by operator"
		} else {
			why = reason
		}
		lines = append(lines, "- Paused: `"+why+"` (resume with `dmb spec resume --root . --slug "+slug+"`)")
	}
	lines = append(lines, "")
	lines = append(lines, "| Spec | Score | Status | Left to 100 | Proof |")
	lines = append(lines, "|---|---:|---|---|---|")
	v, _ := state.Get("specs")
	if v.IsList() {
		items := v.Items()
		for i := range len(items) {
			lines = append(lines, boardSpecRow(items[i]))
		}
	}
	v2, _ := state.Get("reasons")
	if v2.IsList() {
		items2 := v2.Items()
		if len(items2) > 0 {
			lines = append(lines, "")
			lines = append(lines, "## Blocking Gaps")
			lines = append(lines, "")
			for i := range len(items2) {
				if found := items2[i].AsString(); found != nil {
					lines = append(lines, "- "+*found)
				}
			}
		}
	}
	lines = append(lines, "")
	return strings.Join(lines, "\n")
}

func boardGap(state jsonx.Value) string {
	slug := boardDisplay(state, "slug", "")
	lines := []string{"Spec-to-100 board `" + slug + "` is NOT 100% done (" + boardProgress(state) + " fresh at 100):"}
	v, _ := state.Get("specs")
	if v.IsList() {
		items := v.Items()
		for i := range len(items) {
			var spec jsonx.Value = items[i]
			score := boardRenderScore(spec, "effective_score")
			if score >= 100 || boardDisplay(spec, "status", "") == "blocked" && !mcpBool(spec, "tampered") {
				continue
			}
			id := boardDisplay(spec, "id", "")
			title := boardDisplay(spec, "title", "")
			gap := boardDisplay(spec, "gap_to_100", "")
			action := boardDisplay(spec, "next_action", "")
			lines = append(lines, "  - "+id+" ("+strconv.FormatInt(score, 10)+"/100, "+title+"): left="+gap+" | next="+action)
		}
	}
	var stale bool
	v2, _ := state.Get("stale_ids")
	if v2.IsList() {
		items2 := v2.Items()

		stale = len(items2) > 0
	} else {
		stale = false
	}
	if stale {
		lines = append(lines, "Run: dmb spec reverify-all --root . --slug "+slug+" --stale-only")
	} else {
		v3, _ := state.Get("open_ids")
		if v3.IsList() {
			items3 := v3.Items()
			if len(items3) > 0 {
				if found := items3[0].AsString(); found != nil {
					lines = append(lines, "Close gaps and prove 100 via: dmb spec verify --root . --slug "+slug+" --id "+*found)
				}
			}
		}
	}
	return strings.Join(lines, "\n")
}

func boardBanner(state jsonx.Value) string {
	slug := boardDisplay(state, "slug", "")
	title := boardDisplay(state, "title", "")
	size := boardDisplay(state, "size", "M")
	lines := []string{"Resumed Spec-to-100 board `" + slug + "`: " + title, "Progress: verified " + boardProgress(state) + " @100% (avg " + boardDisplayAverage(state) + "/100, size=" + size + ")"}
	v, _ := state.Get("specs")
	if v.IsList() {
		items := v.Items()
		found := false
		for i := range len(items) {
			var spec jsonx.Value = items[i]
			score := boardRenderScore(spec, "effective_score")
			if score >= 100 || boardDisplay(spec, "status", "") == "blocked" {
				continue
			}
			id := boardDisplay(spec, "id", "")
			gap := boardDisplay(spec, "gap_to_100", "")
			lines = append(lines, "Next gap: "+id+" ("+strconv.FormatInt(score, 10)+"/100) — "+gap)
			lines = append(lines, "Next action: "+boardDisplay(spec, "next_action", ""))
			found = true
			break
		}
		if !found {
			lines = append(lines, "Next gap: none (all specs verified at 100%)")
		}
	}
	v2, _ := state.Get("notes")
	if v2.IsList() {
		items2 := v2.Items()
		if len(items2) > 0 {
			lines = append(lines, "Active notes:")
			var start int
			if len(items2) > 5 {
				start = len(items2) - 5
			} else {
				start = 0
			}
			end := len(items2)
			for i := start; i < end; i++ {
				kind := boardDisplay(items2[i], "kind", "note")
				id := boardDisplay(items2[i], "spec_id", "")
				body := firstChars(boardDisplay(items2[i], "body", ""), 120)
				var label string
				if id == "" {
					label = kind
				} else {
					label = kind + " " + id
				}
				lines = append(lines, "  - ["+label+"] "+body)
			}
		}
	}
	return strings.Join(lines, "\n")
}
