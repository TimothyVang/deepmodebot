package dmb

import (
	"encoding/hex"
	"math"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type BoardCheck struct {
	ID        string `json:"id,required"`
	Label     string `json:"label,required"`
	Passed    bool   `json:"passed,required"`
	ProofKind string `json:"proof_kind"`
	ProofCmd  string `json:"proof_cmd"`
}

type BoardSpec struct {
	ID              string      `json:"id,required"`
	Title           string      `json:"title,required"`
	ProofKind       string      `json:"proof_kind,required"`
	ProofCmd        string      `json:"proof_cmd,required"`
	Score           int64       `json:"score,required"`
	Status          string      `json:"status,required"`
	EffectiveScore  int64       `json:"effective_score"`
	Stale           bool        `json:"stale"`
	Tampered        bool        `json:"tampered"`
	GapTo100        string      `json:"gap_to_100,required"`
	NextAction      string      `json:"next_action,required"`
	VerifiedTreeSha string      `json:"verified_tree_sha,required"`
	CurrentProofSha string      `json:"current_proof_sha"`
	Rounds          int64       `json:"rounds,required"`
	BlockEvidence   string      `json:"block_evidence,required"`
	BlockUnblock    string      `json:"block_unblock,required"`
	Subchecks       jsonx.Value `json:"subchecks,required"`
}

type RecentNote struct {
	ID        int64   `json:"id,required"`
	SpecID    string  `json:"spec_id,required"`
	Kind      string  `json:"kind,required"`
	Body      string  `json:"body,required"`
	CreatedAt float64 `json:"created_at,required"`
}

type BoardState struct {
	Slug           string       `json:"slug,required"`
	SessionID      string       `json:"session_id,required"`
	Title          string       `json:"title,required"`
	Size           string       `json:"size,required"`
	MaxRounds      int64        `json:"max_rounds,required"`
	Paused         bool         `json:"paused,required"`
	PauseReason    string       `json:"pause_reason,required"`
	PausedAt       float64      `json:"paused_at,required"`
	Notes          []RecentNote `json:"notes,required"`
	CurrentTreeSha string       `json:"current_tree_sha,required"`
	LockOK         bool         `json:"lock_ok"`
	Passed         bool         `json:"passed"`
	Verdict        string       `json:"verdict"`
	VerifiedFresh  int          `json:"verified_fresh"`
	Total          int          `json:"total"`
	AvgScore       float64      `json:"avg_score"`
	OpenIds        []string     `json:"open_ids"`
	StaleIds       []string     `json:"stale_ids"`
	TamperedIds    []string     `json:"tampered_ids"`
	BlockedIds     []string     `json:"blocked_ids"`
	Reasons        []string     `json:"reasons"`
	Specs          []BoardSpec  `json:"specs"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *BoardState) SetDefaults() {
	v.Verdict = "SPEC_RUBRIC_INCOMPLETE"
}

func boardRecent(db int) ([]RecentNote, error) {
	stmt, err := prepare(db, "SELECT * FROM (SELECT id,spec_id,kind,body,created_at FROM notes ORDER BY id DESC LIMIT 10) ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	var notes []RecentNote
	for {
		v, err := nextRow(db, stmt)
		if err != nil {
			return nil, err
		}
		if !v {
			break
		}
		notes = append(notes, RecentNote{
			ID:        SqliteNumber(stmt, 0),
			SpecID:    columnText(stmt, 1),
			Kind:      columnText(stmt, 2),
			Body:      columnText(stmt, 3),
			CreatedAt: SqliteReal(stmt, 4),
		})
	}
	return notes, nil
}

func boardHeader(db int, slug, tree string) (BoardState, error) {
	stmt, err := prepareBound(db, "SELECT session_id,title,size,max_rounds,paused,pause_reason,paused_at FROM boards WHERE slug=?1", []Param{ParamText{slug}})
	if err != nil {
		return BoardState{}, err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	v, err := nextRow(db, stmt)
	if err != nil {
		return BoardState{}, err
	}
	if !v {
		return BoardState{}, DbError{Message: "corrupt spec board " + jsonx.Encode(slug) + ": missing boards row"}
	}
	v3 := columnText(stmt, 0)
	v4 := columnText(stmt, 1)
	v5 := columnText(stmt, 2)
	v6 := SqliteNumber(stmt, 3)
	v7 := SqliteNumber(stmt, 4) != 0
	v8 := columnText(stmt, 5)
	v9 := SqliteReal(stmt, 6)
	v2, err := boardRecent(db)
	if err != nil {
		return BoardState{}, err
	}
	return BoardState{
		Slug:           slug,
		SessionID:      v3,
		Title:          v4,
		Size:           v5,
		MaxRounds:      v6,
		Paused:         v7,
		PauseReason:    v8,
		PausedAt:       v9,
		Notes:          v2,
		CurrentTreeSha: tree,
		Verdict:        "SPEC_RUBRIC_INCOMPLETE",
	}, nil
}

func boardReasons(state *BoardState) {
	if state.Total == 0 {
		state.Reasons = append(state.Reasons, "board has zero specs")
	}
	if !state.LockOK {
		state.Reasons = append(state.Reasons, "spec lock hash mismatch (specs were altered outside CLI)")
	}
	if !(len(state.TamperedIds) == 0) {
		state.Reasons = append(state.Reasons, "tampered/unbacked 100 receipts on: "+strings.Join(state.TamperedIds, ", "))
	}
	if !(len(state.StaleIds) == 0) {
		state.Reasons = append(state.Reasons, "stale specs after repo edits (run reverify-all): "+strings.Join(state.StaleIds, ", "))
	}
	if !(len(state.OpenIds) == 0) {
		state.Reasons = append(state.Reasons, "specs below 100: "+strings.Join(state.OpenIds, ", "))
	}
	state.Passed = len(state.Reasons) == 0
	if state.Passed {
		state.Verdict = "SPEC_RUBRIC_100_PASSED"
	} else if state.Paused {
		state.Verdict = "SPEC_RUBRIC_PAUSED"
	}
}

func boardScore(state *BoardState, row *BoardSpec, status string, allowBlocked bool) {
	row.EffectiveScore = row.Score
	switch status {
	case "fresh":
		state.VerifiedFresh++
	case "stale":
		row.Stale = true
		row.EffectiveScore = 80
		row.GapTo100 = "STALE: repo files changed after last verify; run reverify-all"
		row.NextAction = "Run dmb spec reverify-all --root . --slug " + state.Slug + " --stale-only"
		state.StaleIds = append(state.StaleIds, row.ID)
	case "tampered":
		row.Tampered = true
		row.EffectiveScore = 0
		row.GapTo100 = "TAMPERED: receipt/lock mismatch; re-verify cleanly"
		state.TamperedIds = append(state.TamperedIds, row.ID)
	case "blocked":
		state.BlockedIds = append(state.BlockedIds, row.ID)
		if !allowBlocked {
			state.OpenIds = append(state.OpenIds, row.ID)
		}
	default:
		state.OpenIds = append(state.OpenIds, row.ID)
	}
}

func boardEvaluate(h *Host, root, slug string, allowBlocked bool) (BoardState, error) {
	db, err := boardOpen(h, root, slug)
	if err != nil {
		return BoardState{}, err
	}
	defer func() {
		SqliteClose(db)
	}()
	snapshotValue := boardSnapshot(h, root, true)
	if err := execute(db, "BEGIN"); err != nil {
		return BoardState{}, err
	}
	state, err := boardHeader(db, slug, snapshotValue.Tree)
	if err != nil {
		return BoardState{}, err
	}
	var locks [][]string
	var sum int64
	sql := "SELECT id,title,proof_kind,proof_cmd,subchecks_json,score,status,gap_to_100,next_action,proof_receipt,receipt_sha256,verified_tree_sha,rounds,block_evidence,block_unblock FROM specs ORDER BY id"
	stmt, err := prepare(db, sql)
	if err != nil {
		return BoardState{}, err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	for {
		v, err := nextRow(db, stmt)
		if err != nil {
			return BoardState{}, err
		}
		if !v {
			break
		}
		id := columnText(stmt, 0)
		raw := columnText(stmt, 4)
		checks, err := jsonx.Decode[[]BoardCheck](raw)
		if err != nil {
			bad := err.(jsonx.Bad)
			return BoardState{}, DbError{Message: "invalid subchecks for " + id + ": " + guardJSONError(raw, bad)}
		}
		v3 := columnText(stmt, 1)
		v4 := columnText(stmt, 2)
		v5 := columnText(stmt, 3)
		v2, err := jsonx.Parse(raw)
		if err != nil {
			v2 = jsonx.Value{}
		}
		row := BoardSpec{
			ID:              id,
			Title:           v3,
			ProofKind:       v4,
			ProofCmd:        v5,
			Subchecks:       v2,
			Score:           SqliteNumber(stmt, 5),
			Status:          columnText(stmt, 6),
			GapTo100:        columnText(stmt, 7),
			NextAction:      columnText(stmt, 8),
			VerifiedTreeSha: columnText(stmt, 11),
			Rounds:          SqliteNumber(stmt, 12),
			BlockEvidence:   columnText(stmt, 13),
			BlockUnblock:    columnText(stmt, 14),
		}
		locks = append(locks, []string{id, row.ProofKind, boardLockedProof(row.ProofCmd, checks)})
		row.CurrentProofSha = boardStamp(snapshotValue, row)
		status := boardProofStatus(h, root, slug, row, columnText(stmt, 9), columnText(stmt, 10), snapshotValue.Tree)
		boardScore(&state, &row, status, allowBlocked)
		sum += row.EffectiveScore
		state.Specs = append(state.Specs, row)
	}
	lock, err := prepareBound(db, "SELECT spec_lock_sha256 FROM boards WHERE slug=?1", []Param{ParamText{slug}})
	if err != nil {
		return BoardState{}, err
	}
	defer func() {
		SqliteFinalize(lock)
	}()
	v, err := nextRow(db, lock)
	if err != nil {
		return BoardState{}, err
	}
	state.LockOK = v && columnText(lock, 0) == hex.EncodeToString(rt.SHA256([]byte(jsonx.Encode(locks))))
	state.Total = len(state.Specs)
	if state.Total > 0 {
		state.AvgScore = math.Round(float64(sum)/float64(state.Total)*10.0) / 10.0
	}
	boardReasons(&state)
	return state, nil
}
