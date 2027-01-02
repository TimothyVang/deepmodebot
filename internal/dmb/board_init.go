package dmb

import (
	"encoding/hex"
	"math"
	"slices"
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type BoardSetup struct {
	Slug    string
	Title   string
	Size    string
	Rounds  int64
	Session string
	Specs   []BoardInput
	Force   bool
	Confirm bool
}

func boardSetup(h *Host, args []string) (BoardSetup, error) {
	found := boardOption(args, "--slug")
	if found == nil {
		return BoardSetup{}, DbError{Message: "--slug is required"}
	}
	raw := *found
	slug, err := boardSlug(raw)
	if err != nil {
		return BoardSetup{}, err
	}
	found2 := boardOption(args, "--title")
	if found2 == nil {
		return BoardSetup{}, DbError{Message: "--title is required"}
	}
	title := *found2
	size := rt.AsciiUpper(rt.Or(boardOption(args, "--size"), "M"))
	if size != "S" && size != "M" && size != "L" {
		return BoardSetup{}, DbError{Message: `--size must be one of ["S", "M", "L"]`}
	}
	value := rt.Or(boardOption(args, "--max-rounds"), "3")
	rounds, err := rt.ParseInt(value, int64(math.MaxInt64))
	if err != nil {
		return BoardSetup{}, DbError{Message: "invalid --max-rounds"}
	}
	session := boardSession(rt.Or(boardOption(args, "--session"), ""))
	v2 := rt.Trim(title)
	v, err := boardInputs(h, args)
	if err != nil {
		return BoardSetup{}, err
	}
	return BoardSetup{
		Slug:    slug,
		Title:   v2,
		Size:    size,
		Rounds:  rounds,
		Session: session,
		Specs:   v,
		Force:   slices.Contains(args, "--force"),
		Confirm: slices.Contains(args, "--confirm-reset"),
	}, nil
}

func boardInsert(db int, spec BoardInput, now float64) error {
	sql := "INSERT INTO specs (id,title,proof_kind,proof_cmd,subchecks_json,score,status,gap_to_100,next_action,updated_at) VALUES (?1,?2,?3,?4,?5,0,'open',?6,?7,?8)"
	if err := executeBound(db, sql, []Param{ParamText{spec.ID}, ParamText{spec.Title}, ParamText{spec.ProofKind}, ParamText{spec.ProofCmd}, ParamText{jsonx.Encode(spec.Subchecks)}, ParamText{spec.GapTo100}, ParamText{spec.NextAction}, ParamReal{now}}); err != nil {
		return err
	}
	return nil
}

// Both init and add-spec derive the lock from the same committed column ordering as status.
func boardNewLock(db int) (string, error) {
	stmt, err := prepare(db, "SELECT id,proof_kind,proof_cmd,subchecks_json FROM specs ORDER BY id")
	if err != nil {
		return "", err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	var locks [][]string
	for {
		v, err := nextRow(db, stmt)
		if err != nil {
			return "", err
		}
		if !v {
			break
		}
		checks, err := jsonx.Decode[[]BoardCheck](columnText(stmt, 3))
		if err != nil {
			return "", DbError{Message: "invalid subchecks"}
		}
		locks = append(locks, []string{columnText(stmt, 0), columnText(stmt, 1), boardLockedProof(columnText(stmt, 2), checks)})
	}
	return hex.EncodeToString(rt.SHA256([]byte(jsonx.Encode(locks)))), nil
}

func boardCreate(h *Host, root string, setup BoardSetup) (BoardState, error) {
	slug := setup.Slug
	path, err := boardPath(h, root, slug)
	if err != nil {
		return BoardState{}, err
	}
	quoted := jsonx.Encode(slug)
	if !(setup.Session == "") && !setup.Confirm {
		if found := boardResolve(h, root, nil, new(setup.Session)); found != nil && *found != slug && !boardRebindOK(h, root, *found) {
			prior := jsonx.Encode(*found)
			return BoardState{}, DbError{Message: "refusing to rebind session " + jsonx.Encode(setup.Session) + " away from incomplete board " + prior + " with unverified open specs; finish/pause " + prior + " or pass --confirm-reset"}
		}
	}
	exists, _ := h.Fs.Exists(path)
	conflict := "spec board " + quoted + " already exists; use add-spec/update/verify or pass --force"
	if exists && !setup.Force {
		return BoardState{}, DbError{Message: conflict}
	}
	if exists && !setup.Confirm && !boardResetOK(h, root, slug) {
		return BoardState{}, DbError{Message: "refusing `init --force` on incomplete board " + quoted + " with unverified open specs; verify/pause first or pass --confirm-reset"}
	}
	baseline := boardTree(h, root)
	now := boardNow(h)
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
			// Reset the existing database inside the insert transaction. A rejected
			// spec must never leave a previously usable board half replaced.
			if exists {
				if err := execute(db, "DELETE FROM notes; DELETE FROM events; DELETE FROM specs; DELETE FROM boards; DELETE FROM sqlite_sequence WHERE name IN ('events','notes')"); err != nil {
					return err
				}
			} else {
				v, err := scalar(db, "SELECT count(*) FROM boards")
				if err != nil {
					return err
				}
				if v != 0 {
					return DbError{Message: conflict}
				}
			}
			for _, spec := range setup.Specs {
				if err := boardInsert(db, spec, now); err != nil {
					return err
				}
			}
			sql := "INSERT INTO boards (slug,session_id,title,size,spec_lock_sha256,baseline_tree_sha,max_rounds,created_at,updated_at) VALUES (?1,?2,?3,?4,?5,?6,?7,?8,?8)"
			v3 := ParamText{slug}
			v4 := ParamText{setup.Session}
			v5 := ParamText{setup.Title}
			v6 := ParamText{setup.Size}
			v2, err := boardNewLock(db)
			if err != nil {
				return err
			}
			if err := executeBound(db, sql, []Param{v3, v4, v5, v6, ParamText{v2}, ParamText{baseline}, ParamInteger{setup.Rounds}, ParamReal{now}}); err != nil {
				return err
			}
			if err := executeBound(db, "INSERT INTO events (spec_id,action,score,detail,created_at) VALUES ('','init',0,?1,?2)", []Param{ParamText{strconv.Itoa(len(setup.Specs)) + " specs"}, ParamReal{now}}); err != nil {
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
	if err := boardPointers(h, root, slug, setup.Session); err != nil {
		return BoardState{}, err
	}
	v, err := boardSync(h, root, slug)
	if err != nil {
		return BoardState{}, err
	}
	return v, nil
}

func boardAdd(h *Host, root string, args []string) (BoardState, error) {
	slug, err := boardTarget(h, root, args)
	if err != nil {
		return BoardState{}, err
	}
	found := boardOption(args, "--spec")
	if found == nil {
		return BoardState{}, DbError{Message: "--spec is required"}
	}
	raw := *found
	spec, err := boardParseSpec(raw)
	if err != nil {
		return BoardState{}, err
	}
	now := boardNow(h)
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
			{
				err := func() (err error) {
					stmt, err := prepareBound(db, "SELECT 1 FROM specs WHERE id=?1", []Param{ParamText{spec.ID}})
					if err != nil {
						return err
					}
					defer func() {
						SqliteFinalize(stmt)
					}()
					v, err := nextRow(db, stmt)
					if err != nil {
						return err
					}
					if v {
						return DbError{Message: "spec " + jsonx.Encode(spec.ID) + " already exists in board " + jsonx.Encode(slug)}
					}
					return nil
				}()
				if err != nil {
					return err
				}
			}
			if err := boardInsert(db, spec, now); err != nil {
				return err
			}
			v, err := boardNewLock(db)
			if err != nil {
				return err
			}
			if err := executeBound(db, "UPDATE boards SET spec_lock_sha256=?1,updated_at=?2", []Param{ParamText{v}, ParamReal{boardNow(h)}}); err != nil {
				return err
			}
			if err := executeBound(db, "INSERT INTO events (spec_id,action,score,detail,created_at) VALUES (?1,'add-spec',0,?2,?3)", []Param{ParamText{spec.ID}, ParamText{spec.Title}, ParamReal{now}}); err != nil {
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
	v, err := boardSync(h, root, slug)
	if err != nil {
		return BoardState{}, err
	}
	return v, nil
}
