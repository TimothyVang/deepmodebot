package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func ptLabel(kind string, number int) string {
	if kind == "pr" {
		return "PR #" + strconv.Itoa(number)
	}
	return "Issue #" + strconv.Itoa(number)
}

func ptSpeakerName(v jsonx.Value) string {
	if boardDisplay(v, "kind", "") == "pr-agent" {
		return "PR-AGENT"
	}
	return rt.AsciiUpper(boardDisplay(v, "role", ""))
}

func ptFullName(v jsonx.Value) string {
	name := ptSpeakerName(v)
	lens := boardDisplay(v, "lens", "")
	if lens == "" {
		return name
	}
	return name + " (" + lens + ")"
}

func ptFold(text string) string {
	var out strings.Builder
	for c := range rt.Chars(text) {
		if c == 96 {
			continue
		}
		if c < 32 || c == 127 {
			out.WriteString(" ")
			continue
		}
		if c < 128 {
			out.WriteRune(rune(c))
			continue
		}
		if c >= 192 && c <= 252 && c != 216 && c != 248 {
			folded := foldedCode(c)
			if folded < 128 {
				out.WriteRune(rune(uint32(folded)))
				continue
			}
		}
		var v string
		switch c {
		case 0x2014, 0x2013, 0x2011, 0xb7:
			v = "-"
		case 0x2022:
			v = "*"
		case 0xd7, 0x2717, 0x2718:
			v = "x"
		case 0x2192:
			v = "->"
		case 0x2190:
			v = "<-"
		case 0x21d2:
			v = "=>"
		case 0x2026:
			v = "..."
		case 0x2018, 0x2019:
			v = "'"
		case 0x201c, 0x201d:
			v = "\""
		case 0x2265:
			v = ">="
		case 0x2264:
			v = "<="
		case 0x2260:
			v = "!="
		case 0x2713, 0x2714:
			v = "v"
		case 0xb0:
			v = "o"
		case 0xa0:
			v = " "
		default:
			v = ""
		}
		out.WriteString(v)
	}
	return simWs(out.String())
}

type PtBattleRules struct {
	Sha     Pattern
	ID      Pattern
	Answer  Pattern
	Vote    Pattern
	Verdict Pattern
	Tally   Pattern
	Finding Pattern
	Word    Pattern
}

func ptBattleRules() PtBattleRules {
	return PtBattleRules{
		Sha:     compileRule("^[0-9a-f]{7,40}$"),
		ID:      compileRule("^[A-Za-z]+\\d+$"),
		Answer:  compileRule(`(?i)^(fixed|dismissed)\b\s*(.*?)(?:\s+in ([0-9a-f]{7,40}))?\s*—\s*(.*)$`),
		Vote:    compileRule(`(?i)^vote:\s*(\S+)(?:\s*—\s*(.*))?$`),
		Verdict: compileRule("(?i)^VERDICT:\\s*((?:NOT )?DONE)"),
		Tally:   compileRule(`(?i)(?:^|[^0-9])(\d{1,3})/(\d{1,3})(?:[^0-9]|$)\s*(PASS|DONE)?`),
		Finding: compileRule("^(P[012]):\\s*(.*)$"),
		Word:    compileRule("[a-z0-9_]+"),
	}
}

type PtTurnText struct {
	Lines []string
	Vote  *string
	Merge bool
}

func ptMove(hit Hit, head string) (string, string) {
	fixed := rt.AsciiLower(hit.Groups[1]) == "fixed"
	var sha string
	if fixed && hit.Groups[3] == "" {
		sha = head
	} else {
		sha = hit.Groups[3]
	}
	var v string
	if fixed {
		v = "FIX"
	} else {
		v = "DISMISS"
	}
	return v, sha
}

func ptAnswerLines(lines *[]string, moves *rt.Map[string, int], hit Hit, who, head string) {
	verb, sha := ptMove(hit, head)
	count := rt.Or(moves.Remove(verb+"/"+sha), 0)
	if count != 0 {
		var amount string
		if count > 1 {
			amount = " x" + strconv.Itoa(count)
		} else {
			amount = ""
		}
		var location string
		if sha == "" {
			location = ""
		} else {
			location = " (in " + sha + ")"
		}
		*lines = append(*lines, who+" used "+verb+"!"+amount+location)
	}
	if hit.Groups[2] == "" {
		*lines = append(*lines, hit.Groups[4])
	} else {
		*lines = append(*lines, hit.Groups[2]+" — "+hit.Groups[4])
	}
}

func ptTurnIntro(p PtBattleRules, v jsonx.Value, gist []string, first bool, previous, hash string) []string {
	name := ptFullName(v)
	var v2 string
	if first {
		v2 = name + " appeared!"
	} else {
		v2 = name + " returns!"
	}
	lines := []string{v2}
	if !(hash == "") && !(previous == "") && !strings.HasPrefix(hash, previous) && !strings.HasPrefix(previous, hash) {
		lines = append(lines, "The head moved to "+hash+".")
	}
	if boardDisplay(v, "kind", "") == "panel" {
		if found := findRule(p.Tally, strings.Join(gist, " "), 0); found != nil {
			word := rt.AsciiUpper(found.Groups[3])
			var suffix string
			if word == "" {
				suffix = ""
			} else {
				suffix = " " + word
			}
			lines = append(lines, "The panel: "+found.Groups[1]+"/"+found.Groups[2]+suffix+".")
		}
	}
	return lines
}

func ptMoveCounts(p PtBattleRules, gist []string, hash string) rt.Map[string, int] {
	var moves rt.Map[string, int]
	for _, text := range gist {
		if found := findRule(p.Answer, text, 0); found != nil {
			verb, sha := ptMove(*found, hash)
			key := verb + "/" + sha
			count, _ := moves.Get(key)
			moves.Insert(key, count+1)
		}
	}
	return moves
}

func ptFindingLines(lines *[]string, finding Hit) {
	severity := finding.Groups[1]
	*lines = append(*lines, "It found a "+severity+": "+finding.Groups[2])
	if severity == "P0" {
		*lines = append(*lines, "A critical hit!")
	}
	if severity == "P1" {
		*lines = append(*lines, "It's super effective!")
	}
}

func ptBallotLines(lines *[]string, p PtBattleRules, text string, who, kind string) *string {
	if found := findRule(p.Vote, text, 0); found != nil {
		word := rt.AsciiUpper(found.Groups[1])
		*lines = append(*lines, who+" voted "+word+"!")
		if !(found.Groups[2] == "") {
			*lines = append(*lines, found.Groups[2])
		}
		var v string
		if word == "PASS" {
			v = "PASS"
		} else {
			v = "FAIL"
		}
		return new(v)
	}
	if found2 := findRule(p.Verdict, text, 0); found2 != nil {
		word := rt.AsciiUpper(found2.Groups[1])
		var v string
		if kind == "verifier" {
			v = who + " voted " + word + "!"
		} else {
			v = who + "'s verdict: " + word + "!"
		}
		*lines = append(*lines, v)
		var v2 string
		if word == "DONE" {
			v2 = "PASS"
		} else {
			v2 = "FAIL"
		}
		return new(v2)
	}
	return nil
}

func ptTurnText(p PtBattleRules, v jsonx.Value, gist []string, first bool, previous string) PtTurnText {
	kind := boardDisplay(v, "kind", "")
	who := ptSpeakerName(v)
	head := boardDisplay(v, "head", "")
	var hash string
	if findRule(p.Sha, head, 0) != nil {
		hash = head
	} else {
		hash = ""
	}
	lines := ptTurnIntro(p, v, gist, first, previous, hash)
	moves := ptMoveCounts(p, gist, hash)
	turn := PtTurnText{Merge: head == "merge note"}
	for _, text := range gist {
		if strings.HasPrefix(text, "Merged") {
			turn.Merge = true
		}
		if found := findRule(p.Finding, text, 0); found != nil {
			ptFindingLines(&lines, *found)
		} else if found2 := findRule(p.Answer, text, 0); found2 != nil {
			ptAnswerLines(&lines, &moves, *found2, who, hash)
		} else if found3 := ptBallotLines(&lines, p, text, who, kind); found3 != nil {
			if turn.Vote == nil {
				turn.Vote = new(*found3)
			}
		} else if strings.HasPrefix(text, "focus: ") {
			lines = append(lines, "It points at: "+text[7:])
		} else if text == "no findings" {
			lines = append(lines, "It found no findings!")
		} else {
			lines = append(lines, text)
		}
	}
	for _, line := range lines {
		turn.Lines = append(turn.Lines, ptFold(line))
	}
	return turn
}

type PtOpenFinding struct {
	Reviewer string
	ID       string
	Words    rt.Set[string]
}

type PtBattleState struct {
	Open      []PtOpenFinding
	Peak      int
	Votes     []jsonx.Value
	PanelSeen bool
	MergeSaid bool
	Seen      rt.Set[string]
	Head      string
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *PtBattleState) SetDefaults() {
	v.Votes = []jsonx.Value{jsonx.Value{}, jsonx.Value{}, jsonx.Value{}}
}

func ptBattleWords(p PtBattleRules, text string) rt.Set[string] {
	var result rt.Set[string]
	lower := rt.AsciiLower(text)
	at := 0
	for at < len(lower) {
		found := findRule(p.Word, lower, at)
		if found == nil {
			break
		}
		if found.End-found.Start > 3 {
			result.Insert(found.Groups[0])
		}
		at = found.End
	}
	return result
}

func ptRefreshFindings(state *PtBattleState, p PtBattleRules, name string, v jsonx.Value, gist []string) {
	// A new report replaces this speaker's previous findings, preserving everyone else's order.
	var active []PtOpenFinding
	for _, finding := range state.Open {
		if finding.Reviewer != name {
			active = append(active, rt.Clone(finding))
		}
	}
	v2, _ := v.Get("findings")
	findings := decisionFields(v2)
	if findings.Len() == 0 {
		var added rt.Set[string]
		for _, line := range gist {
			if findRule(p.Finding, line, 0) != nil && added.Insert(line) {
				active = append(active, PtOpenFinding{Reviewer: name, ID: line, Words: ptBattleWords(p, line)})
			}
		}
	} else {
		keys := slices.Clone(findings.Keys())
		rt.Sort(keys)
		for _, key := range keys {
			v3, _ := findings.Get(key)
			text := rt.Or(v3.AsString(), "")
			active = append(active, PtOpenFinding{Reviewer: name, ID: key, Words: ptBattleWords(p, text)})
		}
	}
	state.Open = active
}

func ptAnswerIndex(open []PtOpenFinding, p PtBattleRules, answer Hit) *int {
	id := rt.Trim(answer.Groups[2])
	if findRule(p.ID, id, 0) != nil {
		for i := range len(open) {
			if open[i].ID == id {
				return new(i)
			}
		}
		return nil
	}
	var v string
	if id == "" {
		v = answer.Groups[4]
	} else {
		v = id
	}
	words := ptBattleWords(p, v)
	var best *int
	largest := 0
	for i := range len(open) {
		overlap := 0
		for _, word := range slices.Clone(words.Items()) {
			if open[i].Words.Has(word) {
				overlap++
			}
		}
		if overlap > largest {
			largest = overlap
			best = new(i)
		}
	}
	return best
}

func ptScoreTurn(state *PtBattleState, p PtBattleRules, v jsonx.Value, gist []string, vote *string) {
	kind := boardDisplay(v, "kind", "")
	if kind == "reviewer" || kind == "pr-agent" {
		ptRefreshFindings(state, p, ptFullName(v), v, gist)
	} else if kind == "author" {
		ptCloseAnswered(state, p, gist)
	} else if kind == "verifier" {
		v2, _ := v.Get("number")
		n := rt.Or(v2.AsInt(), 0)
		if n >= 1 && n <= 3 && vote != nil {
			if state.PanelSeen {
				state.Votes = []jsonx.Value{jsonx.Value{}, jsonx.Value{}, jsonx.Value{}}
				state.PanelSeen = false
			}
			state.Votes[n-1] = cockpitStr(*vote)
		}
	} else if kind == "panel" {
		state.PanelSeen = true
	}
	if state.Peak < len(state.Open) {
		state.Peak = len(state.Open)
	}
}

func ptCloseAnswered(state *PtBattleState, p PtBattleRules, gist []string) {
	for _, line := range gist {
		if len(state.Open) == 0 {
			break
		}
		found := findRule(p.Answer, line, 0)
		if found == nil {
			continue
		}
		if found2 := ptAnswerIndex(state.Open, p, *found); found2 != nil {
			if _, ok := rt.RemoveAt(&state.Open, *found2); !ok {
				continue
			}
		}
	}
}

func ptBattleTurn(state *PtBattleState, p PtBattleRules, v jsonx.Value, merged bool, label string) jsonx.Value {
	gist := visualStrings(v, "gist")
	first := state.Seen.Insert(ptFullName(v))
	turn := ptTurnText(p, v, gist, first, state.Head)
	head := boardDisplay(v, "head", "")
	if findRule(p.Sha, head, 0) != nil {
		state.Head = head
	}
	ptScoreTurn(state, p, v, gist, turn.Vote)
	if merged && !state.MergeSaid && turn.Merge {
		turn.Lines = append(turn.Lines, label+" was merged!")
		state.MergeSaid = true
	}
	score := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "open", B: cockpitNum(len(state.Open))}, rt.Tuple2[string, jsonx.Value]{A: "peak", B: cockpitNum(state.Peak)}, rt.Tuple2[string, jsonx.Value]{A: "votes", B: tourRows(state.Votes)}, rt.Tuple2[string, jsonx.Value]{A: "merged", B: jsonx.Bool(state.MergeSaid)}})
	row := decisionFields(v)
	row.Remove("findings")
	row.Insert("name", cockpitStr(ptSpeakerName(v)))
	row.Insert("lines", modelList(turn.Lines))
	row.Insert("after", score)
	return rulesObj(row)
}

func ptBattle(meta jsonx.Value, found []jsonx.Value) jsonx.Value {
	kind := boardDisplay(meta, "kind", "")
	v, _ := meta.Get("number")
	label := ptLabel(kind, rt.Or(v.AsInt(), 0))
	status := boardDisplay(meta, "state", "")
	p := ptBattleRules()
	state := PtBattleState{Seen: rt.Set[string]{}, Votes: []jsonx.Value{jsonx.Value{}, jsonx.Value{}, jsonx.Value{}}}
	var turns []jsonx.Value
	for _, v2 := range found {
		turns = append(turns, ptBattleTurn(&state, p, v2, status == "merged", label))
	}
	var outro []string
	if status == "merged" {
		if !state.MergeSaid {
			outro = append(outro, label+" was merged!")
		}
	} else if status == "closed" {
		outro = append(outro, label+" was closed.")
	} else {
		outro = append(outro, "The conversation goes on...")
	}
	var opening string
	if kind == "pr" {
		opening = label + " wants to merge!"
	} else {
		opening = label + " was opened!"
	}
	title := ptFold("\"" + boardDisplay(meta, "title", "") + "\"")
	battle := decisionFields(meta)
	battle.Insert("label", cockpitStr(label))
	battle.Insert("intro", modelList([]string{opening, title}))
	battle.Insert("turns", tourRows(turns))
	battle.Insert("outro", modelList(outro))
	return rulesObj(battle)
}
