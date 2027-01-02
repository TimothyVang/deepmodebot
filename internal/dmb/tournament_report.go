package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type TourPortfolioRow struct {
	CounterRisk           string   `json:"counter_risk,required"`
	Entrant               string   `json:"entrant,required"`
	GapKind               string   `json:"gap_kind,required"`
	GraftedInsights       []string `json:"grafted_insights,required"`
	Rank                  int      `json:"rank"`
	Stage                 string   `json:"stage,required"`
	SubmittedReceiptCount int      `json:"submitted_receipt_count,required"`
	Thesis                string   `json:"thesis,required"`
	Title                 string   `json:"title,required"`
	VerifiedReceipts      []string `json:"verified_receipts,required"`
}

type TourPlaced struct {
	Tier  int
	Index int
	Row   TourPortfolioRow
}

func tourPlacement(a, b TourPlaced) int {
	if a.Tier != b.Tier {
		if a.Tier < b.Tier {
			return -1
		}
		return 1
	}
	x := len(a.Row.GraftedInsights)
	y := len(b.Row.GraftedInsights)
	if x != y {
		if x > y {
			return -1
		}
		return 1
	}
	if a.Index < b.Index {
		return -1
	}
	if a.Index > b.Index {
		return 1
	}
	return 0
}

func tourStage(state, entrant jsonx.Value, eliminated rt.Map[string, int]) (int, string) {
	id := boardDisplay(entrant, "id", "")
	v, _ := state.Get("champion")
	if rt.Equal(v.AsString(), new(id)) {
		return 0, "Champion"
	}
	v2, _ := state.Get("runner_up")
	if rt.Equal(v2.AsString(), new(id)) {
		return 1, "Runner-Up"
	}
	tier, ok3 := eliminated.Get(id)
	if !ok3 {
		tier = 9
	}
	if tier == 2 {
		return 2, "Semifinalist"
	}
	if tier == 3 {
		return 3, "Round 1 Contender"
	}
	var label strings.Builder
	for c := range rt.Chars(boardDisplay(entrant, "status", "")) {
		var v3 uint32
		if label.String() == "" {
			v3 = rt.UpperChar(c)
		} else {
			v3 = c
		}
		label.WriteRune(rune(v3))
	}
	if label.String() == "" {
		label.Reset()
		label.WriteString("Active")
	}
	return 4, label.String()
}

func tourMatchResults(state jsonx.Value, eliminated *rt.Map[string, int], verified *rt.Map[string, []string]) {
	for _, game := range rulesRows(state, "matches") {
		result, _ := game.Get("result")
		if rt.Equal(result, jsonx.Value{}) || mcpBool(result, "forfeit") {
			continue
		}
		id := boardDisplay(game, "id", "")
		var tier int
		if id == "final" {
			tier = 1
		} else if strings.HasPrefix(id, "sf-") {
			tier = 2
		} else {
			tier = 3
		}
		for _, loser := range visualStrings(result, "losers") {
			v, ok2 := eliminated.Get(loser)
			if !ok2 {
				v = 9
			}
			if tier < v {
				eliminated.Insert(loser, tier)
			}
		}
		v, _ := result.Get("winner")
		found := v.AsString()
		if found == nil {
			continue
		}
		receipt, _ := result.Get("verified_receipt")
		if !rt.Equal(receipt, jsonx.Value{}) {
			raw := boardDisplay(receipt, "raw", "")
			trusted, _ := verified.GetClone(*found)
			if !slices.Contains(trusted, raw) {
				trusted = append(trusted, raw)
			}
			verified.Insert(*found, trusted)
		}
	}
}

func tourPortfolio(state jsonx.Value) []TourPortfolioRow {
	var eliminated rt.Map[string, int]
	var verified rt.Map[string, []string]
	tourMatchResults(state, &eliminated, &verified)
	entrants := rulesRows(state, "entrants")
	var grafts rt.Map[string, []string]
	for _, entrant := range entrants {
		for _, graft := range rulesRows(entrant, "grafts") {
			source := boardDisplay(graft, "from", "")
			insights, _ := grafts.GetClone(source)
			insights = append(insights, boardDisplay(graft, "insight", ""))
			grafts.Insert(source, insights)
		}
	}
	var placed []TourPlaced
	for i := range len(entrants) {
		var entrant2 jsonx.Value = entrants[i]
		pitch, _ := entrant2.Get("pitch")
		if rt.Equal(pitch, jsonx.Value{}) {
			continue
		}
		id := boardDisplay(entrant2, "id", "")
		tier, stage := tourStage(state, entrant2, eliminated)
		receipts := rulesRows(pitch, "receipts")
		trusted, _ := verified.GetClone(id)
		for _, item := range receipts {
			raw := boardDisplay(item, "raw", "")
			if boardDisplay(item, "kind", "") == "file" && !slices.Contains(trusted, raw) {
				trusted = append(trusted, raw)
			}
		}
		v2 := boardDisplay(pitch, "counter_risk", "")
		v3 := boardDisplay(pitch, "gap_kind", "")
		v, _ := grafts.GetClone(id)
		row := TourPortfolioRow{
			CounterRisk:           v2,
			Entrant:               id,
			GapKind:               v3,
			GraftedInsights:       v,
			Stage:                 stage,
			SubmittedReceiptCount: len(receipts),
			Thesis:                boardDisplay(pitch, "thesis", ""),
			Title:                 boardDisplay(pitch, "title", ""),
			VerifiedReceipts:      trusted,
		}
		placed = append(placed, TourPlaced{Tier: tier, Index: i, Row: row})
	}
	slices.SortStableFunc(placed, tourPlacement)
	var rows []TourPortfolioRow
	for _, item := range placed {
		row := rt.Clone(item.Row)
		row.Rank = len(rows) + 1
		rows = append(rows, row)
	}
	return rows
}

type TourSummary struct {
	Champion             jsonx.Value        `json:"champion,required"`
	EntrantCount         int                `json:"entrant_count,required"`
	PendingPitches       []string           `json:"pending_pitches,required"`
	RankedPortfolio      []TourPortfolioRow `json:"ranked_portfolio,required"`
	RankedPortfolioCount int                `json:"ranked_portfolio_count,required"`
	ReadyMatches         []string           `json:"ready_matches,required"`
	RunnerUp             jsonx.Value        `json:"runner_up,required"`
	Slug                 string             `json:"slug,required"`
}

func tourSummary(state jsonx.Value) (jsonx.Value, error) {
	var pending []string
	var ready []string
	for _, entrant := range rulesRows(state, "entrants") {
		if boardDisplay(entrant, "status", "") == "active" {
			v, _ := entrant.Get("pitch")
			if rt.Equal(v, jsonx.Value{}) {
				pending = append(pending, boardDisplay(entrant, "id", ""))
			}
		}
	}
	for _, game := range rulesRows(state, "matches") {
		if tourReady(state, game) {
			ready = append(ready, boardDisplay(game, "id", ""))
		}
	}
	rows := tourPortfolio(state)
	v, _ := state.Get("champion")
	v2, _ := state.Get("runner_up")
	report := TourSummary{
		Champion:             v,
		RunnerUp:             v2,
		EntrantCount:         cqAckNumber(state, "entrant_count"),
		Slug:                 boardDisplay(state, "slug", ""),
		PendingPitches:       pending,
		ReadyMatches:         ready,
		RankedPortfolioCount: len(rows),
		RankedPortfolio:      rows,
	}
	v3, err := jsonx.Parse(jsonx.Encode(report))
	if err != nil {
		return jsonx.Value{}, DbError{Message: "cannot serialize tournament status"}
	}
	return v3, nil
}

func tourStatus(h *Host, dir string) (jsonx.Value, error) {
	_, _, state, err := tourLoad(h, dir)
	if err != nil {
		return jsonx.Value{}, err
	}
	v, err := tourSummary(state)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v, nil
}

func tourBackticks(values []string) string {
	var quoted []string
	for _, value := range values {
		quoted = append(quoted, "`"+value+"`")
	}
	return strings.Join(quoted, ", ")
}

func tourPortfolioSection(state jsonx.Value, lines *[]string) {
	rows := tourPortfolio(state)
	if len(rows) == 0 {
		return
	}
	*lines = append(*lines, "")
	*lines = append(*lines, "## Full Ranked High-Leverage Portfolio ("+strconv.Itoa(len(rows))+" pitched lenses)")
	*lines = append(*lines, "")
	for _, item := range rows {
		var receipts string
		if len(item.VerifiedReceipts) == 0 {
			receipts = "Submitted receipts: " + strconv.Itoa(item.SubmittedReceiptCount) + " (unjudged)"
		} else {
			receipts = "Verified/disk receipts: " + tourBackticks(item.VerifiedReceipts)
		}
		var grafts string
		if len(item.GraftedInsights) == 0 {
			grafts = ""
		} else {
			grafts = " | Grafted insight: " + strings.Join(item.GraftedInsights, "; ")
		}
		var risk string
		if item.CounterRisk == "" {
			risk = ""
		} else {
			risk = " | Risk: " + item.CounterRisk
		}
		*lines = append(*lines, strconv.Itoa(item.Rank)+". **["+item.Stage+" · `"+item.Entrant+"` · "+item.GapKind+"] "+item.Title+"** — "+item.Thesis+" ("+receipts+grafts+risk+")")
	}
}

func tourLedgerSection(games []jsonx.Value, lines *[]string) {
	*lines = append(*lines, "")
	*lines = append(*lines, "## Bracket ledger")
	*lines = append(*lines, "")
	for _, game := range games {
		result, _ := game.Get("result")
		if rt.Equal(result, jsonx.Value{}) {
			continue
		}
		label := boardDisplay(game, "label", "")
		id := boardDisplay(game, "id", "")
		ok3 := mcpBool(result, "forfeit")
		if !ok3 {
			v, _ := result.Get("winner")
			ok3 = rt.Equal(v, jsonx.Value{})
		}
		if ok3 {
			*lines = append(*lines, "- **"+label+" (`"+id+"`)**: forfeited (all entrants dropped out).")
			continue
		}
		graft, _ := result.Get("graft")
		var note string
		if rt.Equal(graft, jsonx.Value{}) {
			note = ""
		} else {
			note = ", grafted from `" + boardDisplay(graft, "from", "") + "`"
		}
		losers := visualStrings(result, "losers")
		var outcome string
		if len(losers) == 0 {
			outcome = "advanced unopposed"
		} else {
			outcome = "beat " + tourBackticks(losers)
		}
		v2, _ := result.Get("verified_receipt")
		raw := boardDisplay(v2, "raw", "")
		winner := boardDisplay(result, "winner", "")
		judge := boardDisplay(result, "judge_model", "")
		rationale := boardDisplay(result, "rationale", "")
		*lines = append(*lines, "- **"+label+" (`"+id+"`)**: `"+winner+"` "+outcome+" (judge `"+judge+"`, verified `"+raw+"`"+note+"). "+rationale)
	}
}

func tourRunnerSection(state jsonx.Value, lines *[]string) {
	v, _ := state.Get("runner_up")
	found := v.AsString()
	if found == nil {
		*lines = append(*lines, "")
		*lines = append(*lines, "## Runner-up counter-thesis")
		*lines = append(*lines, "")
		*lines = append(*lines, "No opposing finalist survived upstream dropouts.")
		return
	}
	runner := tourEntrant(state, *found)
	pitch, _ := runner.Get("pitch")
	if rt.Equal(pitch, jsonx.Value{}) {
		return
	}
	*lines = append(*lines, "")
	*lines = append(*lines, "## Runner-up counter-thesis: "+boardDisplay(pitch, "title", "")+" (`"+*found+"`)")
	*lines = append(*lines, "")
	*lines = append(*lines, boardDisplay(pitch, "thesis", ""))
	result, _ := tourMatch(state, "final").Get("result")
	if rt.Equal(result, jsonx.Value{}) {
		return
	}
	judge := boardDisplay(result, "judge_model", "")
	v2, _ := result.Get("verified_receipt")
	raw := boardDisplay(v2, "raw", "")
	why := boardDisplay(result, "rationale", "")
	*lines = append(*lines, "")
	*lines = append(*lines, "**Why Champion won the final:** "+why+" (judge `"+judge+"`, checked `"+raw+"`).")
}

func tourMarkdown(state jsonx.Value) (string, error) {
	v, _ := state.Get("champion")
	found := v.AsString()
	if found == nil {
		return "", DbError{Message: "cannot render proposal before Championship final is judged"}
	}
	champion := tourEntrant(state, *found)
	if rt.Equal(champion, jsonx.Value{}) {
		return "", DbError{Message: "unknown champion: " + *found}
	}
	pitch, _ := champion.Get("pitch")
	if rt.Equal(pitch, jsonx.Value{}) {
		return "", DbError{Message: "champion missing pitch"}
	}
	lines := []string{"# Tournament proposal: " + boardDisplay(pitch, "title", ""), "", "**Prompt:** " + boardDisplay(state, "prompt", ""), "**Champion lens:** `" + *found + "` (" + boardDisplay(pitch, "gap_kind", "") + " gap)", "", "## Champion thesis", "", boardDisplay(pitch, "thesis", ""), "", "### Submitted receipts (not independently verified)"}
	for _, receipt := range rulesRows(pitch, "receipts") {
		lines = append(lines, "- ["+boardDisplay(receipt, "kind", "")+"] `"+boardDisplay(receipt, "raw", "")+"`")
	}
	lines = append(lines, "")
	lines = append(lines, "### Judge-verified receipts")
	games := rulesRows(state, "matches")
	for _, game := range games {
		result, _ := game.Get("result")
		if boardDisplay(result, "winner", "") != *found {
			continue
		}
		receipt2, _ := result.Get("verified_receipt")
		if rt.Equal(receipt2, jsonx.Value{}) {
			continue
		}
		lines = append(lines, "- `"+boardDisplay(game, "id", "")+"` (judge `"+boardDisplay(result, "judge_model", "")+"`): `"+boardDisplay(receipt2, "raw", "")+"`")
	}
	grafts := rulesRows(champion, "grafts")
	if !(len(grafts) == 0) {
		lines = append(lines, "")
		lines = append(lines, "### Grafted insights from eliminated contenders")
		for _, graft := range grafts {
			lines = append(lines, "- From `"+boardDisplay(graft, "from", "")+"` ("+boardDisplay(graft, "match", "")+"): "+boardDisplay(graft, "insight", ""))
		}
	}
	risk := boardDisplay(pitch, "counter_risk", "")
	if !(risk == "") {
		lines = append(lines, "")
		lines = append(lines, "**Primary risk to watch:** "+risk)
	}
	tourRunnerSection(state, &lines)
	tourPortfolioSection(state, &lines)
	tourLedgerSection(games, &lines)
	lines = append(lines, "")
	lines = append(lines, "## Decision gate")
	lines = append(lines, "")
	var gate string
	v2, _ := state.Get("runner_up")
	if !rt.Equal(v2, jsonx.Value{}) {
		gate = "Discovery-only requests: reply with **Champion**, **Runner-Up**, or a constraint adjustment before implementation."
	} else {
		gate = "Discovery-only requests: reply with **Champion** or a constraint adjustment before implementation."
	}
	gate += " For an original build request, continue with Champion within the existing delivery scope unless the user asked to choose first."
	lines = append(lines, gate)
	lines = append(lines, "")
	return strings.Join(lines, "\n"), nil
}

func tourSaveReport(h *Host, root, path string, out *string, md string) (string, error) {
	dest := rt.Or(out, "")
	if dest == "" {
		parent, err := rt.ParentPathIn(rt.HostFlavor(), path)
		if err != nil {
			parent = root
		}
		dest = nativeJoin(parent, "proposal.md")
	}
	absolute := rt.IsAbsolute(dest) || strings.HasPrefix(dest, "/")
	var v string
	if absolute {
		v = dest
	} else {
		v = nativeJoin(root, dest)
	}
	target, err := proofContained(h, v, root)
	if err != nil {
		return "", err
	}
	if err := proofWrite(h, target, root, md); err != nil {
		return "", err
	}
	return target, nil
}

func tourRender(h *Host, dir string, out *string) (string, string, error) {
	root, path, state, err := tourLoad(h, dir)
	if err != nil {
		return "", "", err
	}
	md, err := tourMarkdown(state)
	if err != nil {
		return "", "", err
	}
	dest, err := tourSaveReport(h, root, path, out, md)
	if err != nil {
		return "", "", err
	}
	return dest, md, nil
}
