package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type TourPitch struct {
	Entrant     string
	Title       string
	Thesis      string
	GapKind     string
	Receipts    []string
	CounterRisk string
}

type TourRebut struct {
	MatchID string
	Entrant string
	Target  string
	Attack  string
	Receipt string
}

func tourPitchFields(opts TourPitch) error {
	if rt.Trim(opts.Title) == "" {
		return DbError{Message: "--title must be non-empty"}
	}
	if rt.Trim(opts.Thesis) == "" {
		return DbError{Message: "--thesis must be non-empty"}
	}
	if !ciIn([]string{"architecture", "research", "hybrid"}, opts.GapKind) {
		return DbError{Message: "invalid --gap-kind " + simDebug(opts.GapKind) + "; expected architecture, research, or hybrid"}
	}
	if len(opts.Receipts) == 0 {
		return DbError{Message: "at least one --receipt is required"}
	}
	return nil
}

func tourPitchChange(h *Host, state jsonx.Value, root string, opts TourPitch) (jsonx.Value, error) {
	id := opts.Entrant
	for _, item := range rulesRows(state, "matches") {
		v, _ := item.Get("result")
		if !v.IsNull() && tourMember(item, id) {
			return jsonx.Value{}, DbError{Message: "entrant " + id + " has an already judged match; its pitch is frozen"}
		}
	}
	var receipts []jsonx.Value
	for _, raw := range opts.Receipts {
		v, err := tourReceipt(h, raw, root)
		if err != nil {
			return jsonx.Value{}, err
		}
		receipts = append(receipts, v)
	}
	entrant := tourEntrant(state, id)
	if entrant.IsNull() {
		return jsonx.Value{}, DbError{Message: "unknown entrant: " + id}
	}
	status := boardDisplay(entrant, "status", "")
	if status != "active" {
		return jsonx.Value{}, DbError{Message: "entrant " + id + " is " + status}
	}
	var pitch rt.Map[string, jsonx.Value]
	pitch.Insert("title", cockpitStr(rt.Trim(opts.Title)))
	pitch.Insert("thesis", cockpitStr(rt.Trim(opts.Thesis)))
	pitch.Insert("gap_kind", cockpitStr(opts.GapKind))
	pitch.Insert("receipts", tourRows(receipts))
	pitch.Insert("counter_risk", cockpitStr(rt.Trim(opts.CounterRisk)))
	return tourReplace(state, "entrants", tourPut(entrant, "pitch", rulesObj(pitch))), nil
}

func tourPitch(h *Host, dir string, opts TourPitch) (int, error) {
	if err := tourPitchFields(opts); err != nil {
		return 0, err
	}
	root, path, state, err := tourLoad(h, dir)
	if err != nil {
		return 0, err
	}
	updated, err := tourPitchChange(h, state, root, opts)
	if err != nil {
		return 0, err
	}
	if err := tourSave(h, path, root, updated); err != nil {
		return 0, err
	}
	return len(opts.Receipts), nil
}

func tourRebutMatch(state jsonx.Value, opts TourRebut) (jsonx.Value, error) {
	mid := opts.MatchID
	pending := tourUnfinished(state, mid)
	if !(len(pending) == 0) {
		return jsonx.Value{}, DbError{Message: "match " + mid + " waits on feeder matches: " + strings.Join(pending, ", ")}
	}
	item := tourMatch(state, mid)
	if item.IsNull() {
		return jsonx.Value{}, DbError{Message: "unknown match: " + mid}
	}
	v, _ := item.Get("result")
	if !v.IsNull() {
		return jsonx.Value{}, DbError{Message: "match " + mid + " is already judged"}
	}
	for _, id := range []string{opts.Entrant, opts.Target} {
		if !tourMember(item, id) {
			return jsonx.Value{}, DbError{Message: id + " is not in match " + mid}
		}
		entrant := tourEntrant(state, id)
		if entrant.IsNull() {
			return jsonx.Value{}, DbError{Message: "unknown entrant: " + id}
		}
		status := boardDisplay(entrant, "status", "")
		if status != "active" {
			return jsonx.Value{}, DbError{Message: "entrant " + id + " is " + status + " and cannot participate in rebuttals"}
		}
		if !tourHasPitch(state, id) {
			return jsonx.Value{}, DbError{Message: "entrant " + id + " has not submitted a pitch yet"}
		}
	}
	return item, nil
}

func tourRebutChange(h *Host, state jsonx.Value, root string, opts TourRebut) (jsonx.Value, error) {
	item, err := tourRebutMatch(state, opts)
	if err != nil {
		return jsonx.Value{}, err
	}
	var fields rt.Map[string, jsonx.Value]
	fields.Insert("entrant", cockpitStr(opts.Entrant))
	fields.Insert("target", cockpitStr(opts.Target))
	fields.Insert("attack", cockpitStr(rt.Trim(opts.Attack)))
	v, err := tourReceipt(h, opts.Receipt, root)
	if err != nil {
		return jsonx.Value{}, err
	}
	fields.Insert("receipt", v)
	rows := rulesRows(item, "rebuttals")
	rows = append(rows, rulesObj(fields))
	return tourReplace(state, "matches", tourPut(item, "rebuttals", tourRows(rows))), nil
}

func tourRebut(h *Host, dir string, opts TourRebut) error {
	if rt.Trim(opts.Attack) == "" {
		return DbError{Message: "--attack must be non-empty"}
	}
	if opts.Entrant == opts.Target {
		return DbError{Message: "--entrant and --target must differ"}
	}
	root, path, state, err := tourLoad(h, dir)
	if err != nil {
		return err
	}
	updated, err := tourRebutChange(h, state, root, opts)
	if err != nil {
		return err
	}
	if err := tourSave(h, path, root, updated); err != nil {
		return err
	}
	return nil
}

func tourMatch(state jsonx.Value, id string) jsonx.Value {
	for _, item := range rulesRows(state, "matches") {
		if boardDisplay(item, "id", "") == id {
			return item
		}
	}
	return jsonx.Value{}
}

func tourMember(item jsonx.Value, id string) bool {
	return slices.Contains(cockpitStrings(item, "entrants"), id)
}
