package dmb

import (
	"math"
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func boardMarkChecks(checks *[]BoardCheck, changes []string) error {
	if len(changes) == 0 {
		return nil
	}
	var positions rt.Map[string, int]
	for i := range len(*checks) {
		positions.Insert((*checks)[i].ID, i)
	}
	for _, item := range changes {
		fields := rt.SplitN(item, "=", 2)
		if len(fields) != 2 {
			return DbError{Message: "invalid --check " + jsonx.Encode(item) + "; expected 'CheckID=pass|fail'"}
		}
		pos, ok := positions.Get(rt.Trim(fields[0]))
		if !ok {
			return DbError{Message: "unknown subcheck or status in --check " + jsonx.Encode(item)}
		}
		subject := rt.AsciiLower(rt.Trim(fields[1]))
		switch subject {
		case "pass", "true", "1":
			(*checks)[pos].Passed = true
		case "fail", "false", "0":
			(*checks)[pos].Passed = false
		default:
			return DbError{Message: "unknown subcheck or status in --check " + jsonx.Encode(item)}
		}
	}
	return nil
}

func boardWipScore(slug, sid string, explicit *int64, checks []BoardCheck) (int64, error) {
	if explicit != nil {
		if *explicit > 80 {
			return 0, DbError{Message: "score " + strconv.FormatInt(*explicit, 10) + " > 80 is forbidden via `update`. Maximum unverified WIP score is 80; run `dmb spec verify --root . --slug " + slug + " --id " + sid + "` to prove 100 with external evidence."}
		}
		switch *explicit {
		case 0, 25, 50, 75, 80:
			return *explicit, nil
		default:
			return 0, DbError{Message: "--score must be an anchored WIP tier in [0, 25, 50, 75, 80] (got " + strconv.FormatInt(*explicit, 10) + ")"}
		}
	}
	if len(checks) == 0 {
		return 0, DbError{Message: "update requires --score <0|25|50|75|80> (or subchecks via --check)"}
	}
	passed := 0
	for _, check := range checks {
		if check.Passed {
			passed++
		}
	}
	return int64((passed*80 + len(checks)/2) / len(checks)), nil
}

func boardChangeRow(db int, slug, sid string) (string, string, error) {
	stmt, err := prepareBound(db, "SELECT proof_kind,subchecks_json FROM specs WHERE id=?1", []Param{ParamText{sid}})
	if err != nil {
		return "", "", err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	v, err := nextRow(db, stmt)
	if err != nil {
		return "", "", err
	}
	if !v {
		return "", "", DbError{Message: "unknown spec id " + jsonx.Encode(sid) + " in board " + jsonx.Encode(slug)}
	}
	return columnText(stmt, 0), columnText(stmt, 1), nil
}

func boardChange(h *Host, root string, args []string) (_ BoardState, err error) {
	slug, err := boardTarget(h, root, args)
	if err != nil {
		return BoardState{}, err
	}
	found := boardOption(args, "--id")
	if found == nil {
		return BoardState{}, DbError{Message: "--id is required"}
	}
	sid := *found
	blocking := args[0] == "block"
	var v string
	if blocking {
		v = "--evidence"
	} else {
		v = "--gap"
	}
	gap := rt.Trim(rt.Or(boardOption(args, v), ""))
	var v2 string
	if blocking {
		v2 = "--unblock"
	} else {
		v2 = "--next"
	}
	action := rt.Trim(rt.Or(boardOption(args, v2), ""))
	var explicit *int64
	if blocking {
		if len(gap) < 6 || len(action) < 6 {
			return BoardState{}, DbError{Message: "--evidence and --unblock must each be at least 6 characters"}
		}
	} else {
		if len(gap) < 6 {
			return BoardState{}, DbError{Message: "--gap must describe the concrete delta left to reach 100 (at least 6 chars)"}
		}
		if len(action) < 6 {
			return BoardState{}, DbError{Message: "--next must state the concrete next action (at least 6 chars)"}
		}
		if found2 := boardOption(args, "--score"); found2 != nil {
			score, err := rt.ParseInt(*found2, int64(math.MaxInt64))
			if err != nil {
				return BoardState{}, DbError{Message: "invalid --score"}
			}
			explicit = new(score)
		}
	}
	now := boardNow(h)
	// Keep the read, proof invalidation and event together even under concurrent updates.
	{
		err := func() (err error) {
			db, err := boardOpen(h, root, slug)
			if err != nil {
				return err
			}
			defer func() {
				SqliteClose(db)
			}()
			if err := execute(db, "BEGIN IMMEDIATE"); err != nil {
				return err
			}
			defer func() {
				if err != nil {
					_ = execute(db, "ROLLBACK")
				}
			}()
			kind, raw, err := boardChangeRow(db, slug, sid)
			if err != nil {
				return err
			}
			var score2 int64
			if blocking {
				if err := executeBound(db, "UPDATE specs SET status='blocked', score=CASE WHEN score=100 THEN 75 ELSE score END, gap_to_100=?1, next_action=?2, block_evidence=?3, block_unblock=?4, proof_receipt='', receipt_sha256='', verified_tree_sha='', updated_at=?5 WHERE id=?6", []Param{ParamText{"BLOCKED: " + gap}, ParamText{"UNBLOCK: " + action}, ParamText{gap}, ParamText{action}, ParamReal{now}, ParamText{sid}}); err != nil {
					return err
				}
			} else {
				if kind == "artifact" && boardOption(args, "--artifact") != nil {
					return DbError{Message: "refusing --artifact override for locked artifact spec " + jsonx.Encode(sid) + " via update"}
				}
				checks, err := jsonx.Decode[[]BoardCheck](raw)
				if err != nil {
					bad := err.(jsonx.Bad)
					return DbError{Message: "invalid subchecks: " + guardJSONError(raw, bad)}
				}
				if err := boardMarkChecks(&checks, boardMulti(args, "--check")); err != nil {
					return err
				}
				v3, err := boardWipScore(slug, sid, explicit, checks)
				if err != nil {
					return err
				}
				score2 = v3
				if err := executeBound(db, "UPDATE specs SET score=?1, status='open', gap_to_100=?2, next_action=?3, subchecks_json=?4, proof_receipt='', receipt_sha256='', verified_tree_sha='', updated_at=?5 WHERE id=?6", []Param{ParamInteger{score2}, ParamText{gap}, ParamText{action}, ParamText{jsonx.Encode(checks)}, ParamReal{now}, ParamText{sid}}); err != nil {
					return err
				}
			}
			if err := executeBound(db, "INSERT INTO events (spec_id,action,score,detail,created_at) VALUES (?1,?2,?3,?4,?5)", []Param{ParamText{sid}, ParamText{args[0]}, ParamInteger{score2}, ParamText{firstChars(gap, 200)}, ParamReal{now}}); err != nil {
				return err
			}
			if err := executeBound(db, "UPDATE boards SET updated_at=?1 WHERE slug=?2", []Param{ParamReal{now}, ParamText{slug}}); err != nil {
				return err
			}
			if err := execute(db, "COMMIT"); err != nil {
				return err
			}
			return nil
		}()
		if err != nil {
			return BoardState{}, err
		}
	}
	v3, err := boardSync(h, root, slug)
	if err != nil {
		return BoardState{}, err
	}
	return v3, nil
}
