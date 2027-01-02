package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type TourJudge struct {
	MatchID         string
	Winner          string
	JudgeModel      string
	VerifiedReceipt string
	Rationale       string
	GraftFrom       string
	GraftInsight    string
}

func tourRows(rows []jsonx.Value) jsonx.Value {
	v, err := jsonx.Parse(jsonx.Encode(rows))
	if err != nil {
		v = jsonx.Value{}
	}
	return v
}

func tourPut(obj jsonx.Value, key string, val jsonx.Value) jsonx.Value {
	fields := decisionFields(obj)
	fields.Insert(key, val)
	return rulesObj(fields)
}

func tourReplace(state jsonx.Value, key string, row jsonx.Value) jsonx.Value {
	rows := rulesRows(state, key)
	id := boardDisplay(row, "id", "")
	for i := range len(rows) {
		if boardDisplay(rows[i], "id", "") != id {
			continue
		}
		rows[i] = row
		return tourPut(state, key, tourRows(rows))
	}
	return state
}

func tourEntrant(state jsonx.Value, id string) jsonx.Value {
	v, _ := state.Get("entrants")
	if v.IsList() {
		items := v.Items()
		for i := range len(items) {
			if boardDisplay(items[i], "id", "") == id {
				return items[i]
			}
		}
	}
	return jsonx.Value{}
}

func tourEntrantStatus(state jsonx.Value, id string) string {
	return boardDisplay(tourEntrant(state, id), "status", "")
}

func tourHasPitch(state jsonx.Value, id string) bool {
	v, _ := tourEntrant(state, id).Get("pitch")
	return !v.IsNull()
}

func tourUnfinished(state jsonx.Value, matchID string) []string {
	var pending []string
	for _, m := range rulesRows(state, "matches") {
		v, _ := m.Get("next_match")
		if rt.Equal(v.AsString(), new(matchID)) {
			v2, _ := m.Get("result")
			if v2.IsNull() {
				pending = append(pending, boardDisplay(m, "id", ""))
			}
		}
	}
	return pending
}

func tourReady(state, m jsonx.Value) bool {
	v, _ := m.Get("result")
	if !v.IsNull() || !(len(tourUnfinished(state, boardDisplay(m, "id", ""))) == 0) {
		return false
	}
	active := false
	for _, id := range visualStrings(m, "entrants") {
		if tourEntrantStatus(state, id) != "active" {
			continue
		}
		if !tourHasPitch(state, id) {
			return false
		}
		active = true
	}
	return active
}

// A forfeited feeder sends no winner. Even an empty downstream match can
// therefore forfeit once all of its feeders have finished.
func tourAllDropped(matchesValue []jsonx.Value, i int, state jsonx.Value) bool {
	id := boardDisplay(matchesValue[i], "id", "")
	fed := false
	var pending bool
	found := false
	for _, feeder := range matchesValue {
		v, _ := feeder.Get("next_match")
		if !rt.Equal(v.AsString(), new(id)) {
			continue
		}
		fed = true
		v2, _ := feeder.Get("result")
		if v2.IsNull() {
			pending = true
			found = true
			break
		}
	}
	if !found {
		pending = false
	}
	if pending {
		return false
	}
	entrants := visualStrings(matchesValue[i], "entrants")
	if !fed && len(entrants) == 0 {
		return false
	}
	var allDropped bool
	found2 := false
	for _, entrant := range entrants {
		if tourEntrantStatus(state, entrant) != "dropout" {
			allDropped = false
			found2 = true
			break
		}
	}
	if !found2 {
		allDropped = true
	}
	return allDropped
}

func tourForfeits(state jsonx.Value) jsonx.Value {
	matchesValue := rulesRows(state, "matches")
	result, err := jsonx.Parse(`{"winner":null,"losers":[],"forfeit":true,"judge_model":"forfeit","verified_receipt":null,"rationale":"All entrants in match dropped out.","graft":null}`)
	if err != nil {
		result = jsonx.Value{}
	}
	for {
		changed := false
		for i := range len(matchesValue) {
			v, _ := matchesValue[i].Get("result")
			if !v.IsNull() {
				continue
			}
			if !tourAllDropped(matchesValue, i, state) {
				continue
			}
			matchesValue[i] = tourPut(matchesValue[i], "result", result)
			changed = true
		}
		if !changed {
			break
		}
	}
	return tourPut(state, "matches", tourRows(matchesValue))
}

func tourRunnerUp(state jsonx.Value, champion string) jsonx.Value {
	matchesValue := rulesRows(state, "matches")
	n := len(matchesValue)
	for n > 0 {
		n--
		result, _ := matchesValue[n].Get("result")
		if mcpBool(result, "forfeit") {
			continue
		}
		for _, id := range visualStrings(result, "losers") {
			if id != champion && tourHasPitch(state, id) {
				return cockpitStr(id)
			}
		}
	}
	return jsonx.Value{}
}

func tourDropout(h *Host, dir string, id, reason string) error {
	text := rt.Trim(reason)
	if text == "" {
		return DbError{Message: "--reason must be non-empty"}
	}
	root, path, state, err := tourLoad(h, dir)
	if err != nil {
		return err
	}
	v, _ := state.Get("champion")
	if rt.Equal(v.AsString(), new(id)) {
		return DbError{Message: "cannot mark crowned champion " + id + " as dropout"}
	}
	entrant := tourEntrant(state, id)
	if entrant.IsNull() {
		return DbError{Message: "unknown entrant: " + id}
	}
	status := boardDisplay(entrant, "status", "")
	if status != "active" {
		return DbError{Message: "entrant " + id + " is already " + status}
	}
	dropped := tourPut(entrant, "status", cockpitStr("dropout"))
	row := tourPut(dropped, "dropout_reason", cockpitStr(text))
	if err := tourSave(h, path, root, tourForfeits(tourReplace(state, "entrants", row))); err != nil {
		return err
	}
	return nil
}

func tourOpponents(state jsonx.Value, args TourJudge) ([]string, error) {
	id := args.MatchID
	pending := tourUnfinished(state, id)
	if !(len(pending) == 0) {
		return nil, DbError{Message: "match " + id + " waits on feeder matches: " + strings.Join(pending, ", ")}
	}
	m := tourMatch(state, id)
	if m.IsNull() {
		return nil, DbError{Message: "unknown match: " + id}
	}
	v, _ := m.Get("result")
	if !v.IsNull() {
		return nil, DbError{Message: "match " + id + " is already judged"}
	}
	var losers []string
	var unpitched []string
	winnerPresent := false
	for _, entrant := range visualStrings(m, "entrants") {
		if tourEntrantStatus(state, entrant) != "active" {
			continue
		}
		if !tourHasPitch(state, entrant) {
			unpitched = append(unpitched, entrant)
		}
		if entrant == args.Winner {
			winnerPresent = true
		} else {
			losers = append(losers, entrant)
		}
	}
	if !winnerPresent && len(losers) == 0 {
		return nil, DbError{Message: "match " + id + " has no active entrants"}
	}
	if !(len(unpitched) == 0) {
		return nil, DbError{Message: "match " + id + " has entrants without pitches: " + strings.Join(unpitched, ", ")}
	}
	if !winnerPresent {
		return nil, DbError{Message: "winner " + args.Winner + " is not an active entrant in " + id}
	}
	return losers, nil
}

func tourJudgeGraft(args TourJudge, losers []string) (jsonx.Value, error) {
	if args.GraftInsight == "" && args.GraftFrom == "" {
		return jsonx.Value{}, nil
	}
	if rt.Trim(args.GraftInsight) == "" || rt.Trim(args.GraftFrom) == "" {
		return jsonx.Value{}, DbError{Message: "--graft and --graft-from must be provided together"}
	}
	if !slices.Contains(losers, args.GraftFrom) {
		return jsonx.Value{}, DbError{Message: "--graft-from " + args.GraftFrom + " is not an eliminated opponent in " + args.MatchID}
	}
	var fields rt.Map[string, jsonx.Value]
	fields.Insert("from", cockpitStr(args.GraftFrom))
	fields.Insert("match", cockpitStr(args.MatchID))
	fields.Insert("insight", cockpitStr(rt.Trim(args.GraftInsight)))
	return rulesObj(fields), nil
}

func tourApplyResult(state jsonx.Value, args TourJudge, losers []string, verified jsonx.Value) (jsonx.Value, *string, error) {
	graft, err := tourJudgeGraft(args, losers)
	if err != nil {
		return jsonx.Value{}, nil, err
	}
	entrants := rulesRows(state, "entrants")
	for i := range len(entrants) {
		id := boardDisplay(entrants[i], "id", "")
		if id == args.Winner && !graft.IsNull() {
			grafts := rulesRows(entrants[i], "grafts")
			grafts = append(grafts, graft)
			entrants[i] = tourPut(entrants[i], "grafts", tourRows(grafts))
		} else if slices.Contains(losers, id) {
			entrants[i] = tourPut(entrants[i], "status", cockpitStr("eliminated"))
		}
	}
	var fields rt.Map[string, jsonx.Value]
	fields.Insert("winner", cockpitStr(args.Winner))
	fields.Insert("losers", modelList(losers))
	fields.Insert("judge_model", cockpitStr(rt.Trim(args.JudgeModel)))
	fields.Insert("verified_receipt", verified)
	fields.Insert("rationale", cockpitStr(rt.Trim(args.Rationale)))
	fields.Insert("graft", graft)
	m := tourMatch(state, args.MatchID)
	updated := tourPut(state, "entrants", tourRows(entrants))
	updated = tourReplace(updated, "matches", tourPut(m, "result", rulesObj(fields)))
	v, _ := m.Get("next_match")
	next := v.AsString()
	if next != nil {
		dest := tourMatch(updated, *next)
		if !dest.IsNull() && !tourMember(dest, args.Winner) {
			ids := visualStrings(dest, "entrants")
			ids = append(ids, args.Winner)
			updated = tourReplace(updated, "matches", tourPut(dest, "entrants", modelList(ids)))
		}
	} else {
		var runner jsonx.Value
		if len(losers) == 0 {
			runner = tourRunnerUp(updated, args.Winner)
		} else {
			runner = cockpitStr(losers[0])
		}
		updated = tourPut(updated, "champion", cockpitStr(args.Winner))
		updated = tourPut(updated, "runner_up", runner)
	}
	return updated, next, nil
}

func tourJudge(h *Host, dir string, args TourJudge) (*string, error) {
	if rt.Trim(args.JudgeModel) == "" {
		return nil, DbError{Message: "--judge-model must be non-empty"}
	}
	if rt.Trim(args.Rationale) == "" {
		return nil, DbError{Message: "--rationale must be non-empty"}
	}
	root, path, state, err := tourLoad(h, dir)
	if err != nil {
		return nil, err
	}
	losers, err := tourOpponents(state, args)
	if err != nil {
		return nil, err
	}
	verified, err := tourReceipt(h, args.VerifiedReceipt, root)
	if err != nil {
		return nil, err
	}
	updated, next, err := tourApplyResult(state, args, losers, verified)
	if err != nil {
		return nil, err
	}
	if err := tourSave(h, path, root, updated); err != nil {
		return nil, err
	}
	return next, nil
}
