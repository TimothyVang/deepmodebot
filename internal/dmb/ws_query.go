package dmb

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type WsQueryHit struct {
	Kind      string `json:"kind,required"`
	Line      int64  `json:"line,required"`
	Name      string `json:"name,required"`
	RelPath   string `json:"rel_path,required"`
	RepoName  string `json:"repo_name,required"`
	Signature string `json:"signature,required"`
}

func wsFtsQuery(term string) string {
	var parts []string
	for _, word := range rt.Fields(term) {
		prefixValue := len(word) > 1 && strings.HasSuffix(word, "*")
		var end int
		if prefixValue {
			end = len(word) - 1
		} else {
			end = len(word)
		}
		core := mdTrim(word[:end], "\"")
		if core == "" {
			continue
		}
		escaped := rt.Replace(core, "\"", "\"\"")
		var v string
		if prefixValue {
			v = "\"" + escaped + "\"*"
		} else {
			v = "\"" + escaped + "\""
		}
		parts = append(parts, v)
	}
	return strings.Join(parts, " ")
}

func wsHits(db int, term *string, repo *WsRepo, limit int) ([]WsQueryHit, error) {
	sql := "SELECT s.rel_path,s.line,s.kind,s.name,s.signature,r.name FROM symbols s JOIN repos r ON r.repo_key=s.repo_key"
	var params []Param
	if term != nil {
		query := wsFtsQuery(*term)
		if query == "" {
			return []WsQueryHit{}, nil
		}
		sql += " JOIN symbols_fts f ON f.rowid=s.id WHERE symbols_fts MATCH ?"
		params = append(params, ParamText{query})
	} else {
		sql += " WHERE 1=1"
	}
	if repo != nil {
		sql += " AND s.repo_key=?"
		params = append(params, ParamText{repo.RepoKey})
		if repo.WorktreeKey == "" || repo.WorktreeKey == repo.RepoKey {
			sql += " AND s.worktree_key=''"
		} else {
			// A replacement file may have no matching symbols. Shadow the whole
			// baseline file before applying the result limit.
			params = append(params, ParamText{repo.WorktreeKey})
			wt := "?" + strconv.Itoa(len(params))
			sql += (" AND (s.worktree_key=" + wt + " OR (s.worktree_key='' AND NOT EXISTS (SELECT 1 FROM files ov WHERE ov.repo_key=s.repo_key AND ov.worktree_key=" + wt + " AND ov.rel_path=s.rel_path) AND NOT EXISTS (SELECT 1 FROM worktree_deleted wd WHERE wd.repo_key=s.repo_key AND wd.worktree_key=" + wt + " AND wd.rel_path=s.rel_path)))")
		}
	} else if term != nil {
		sql += " AND (s.worktree_key='' OR NOT EXISTS (SELECT 1 FROM files fb WHERE fb.repo_key=s.repo_key AND fb.worktree_key=''))"
	}
	sql += " ORDER BY "
	if term != nil {
		sql += "bm25(symbols_fts,10.0,3.0,1.0),"
	}
	sql += "s.rel_path,s.line LIMIT ?"
	var v int64
	if limit == 0 {
		v = 1
	} else {
		v = int64(limit)
	}
	params = append(params, ParamInteger{v})
	stmt, err := prepareBound(db, sql, params)
	if err != nil {
		failure := err.(DbError)
		if term != nil {
			return []WsQueryHit{}, nil
		}
		return nil, DbError{Message: failure.Message}
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	var rows []WsQueryHit
	for {
		v2, err := nextRow(db, stmt)
		if err != nil {
			return nil, err
		}
		if !v2 {
			break
		}
		rows = append(rows, WsQueryHit{
			RelPath:   columnText(stmt, 0),
			Line:      SqliteNumber(stmt, 1),
			Kind:      columnText(stmt, 2),
			Name:      columnText(stmt, 3),
			Signature: columnText(stmt, 4),
			RepoName:  columnText(stmt, 5),
		})
	}
	return rows, nil
}

func wsQueryPrint(h *Host, opts WsOpts, term *string, rows []WsQueryHit) error {
	query := opts.Cmd == "query"
	raw := rt.Or(term, "")
	if opts.AsJSON {
		var key string
		if query {
			key = "\"query\":" + jsonx.Encode(raw) + ","
		} else {
			key = ""
		}
		doc := "{\"count\":" + strconv.Itoa(len(rows)) + "," + key + "\"results\":" + jsonx.Encode(rows) + "}"
		if err := h.Stdio.Write([]byte(prettyJSON(doc) + "\n")); err != nil {
			return err
		}
		return nil
	}
	if query && len(rows) == 0 {
		if err := h.Stdio.Write([]byte("no matches for '" + raw + "'\n")); err != nil {
			return err
		}
		return nil
	}
	multi := false
	if query && opts.AllRepos {
		for _, row := range rows {
			if row.RepoName != rows[0].RepoName {
				multi = true
				break
			}
		}
	}
	for _, row := range rows {
		var prefixValue string
		if multi {
			prefixValue = "[" + row.RepoName + "] "
		} else {
			prefixValue = ""
		}
		if err := h.Stdio.Write([]byte(prefixValue + row.RelPath + ":" + strconv.FormatInt(row.Line, 10) + " " + row.Kind + " " + row.Signature + "\n")); err != nil {
			return err
		}
	}
	return nil
}

func wsQueryHasRepo(db int, key string) bool {
	stmt, err := prepareBound(db, "SELECT 1 FROM repos WHERE repo_key=?", []Param{ParamText{key}})
	if err != nil {
		return false
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	v, _ := nextRow(db, stmt)
	return v
}

func wsQuery(h *Host, opts WsOpts) (byte, error) {
	query := opts.Cmd == "query"
	var term *string
	path := "."
	if len(opts.Positionals) == 0 {
		if query {
			return 0, DbError{Message: "query requires <term>"}
		}
	} else if !query && wsIsDir(h, opts.Positionals[0]) {
		path = opts.Positionals[0]
	} else {
		term = new(opts.Positionals[0])
		v, ok := rt.At(opts.Positionals, 1)
		if !ok {
			v = "."
		}
		path = v
	}
	repo := wsRepo(h, path)
	file := wsDBPath(h, opts.DB, opts.UseGlobal, repo)
	exists, _ := h.Fs.Exists(file)
	fast := WsOpts{Offline: true, NoOrca: true, Fast: true, MaxBytes: 1400, Limit: 15, Depth: 2, Days: 30.0, Format: "text"}
	if !exists {
		if err := wsQueryCreateIndex(h, file, repo, fast); err != nil {
			return 0, err
		}
	}
	db, err := wsOpen(h, file, opts.NoSync)
	if err != nil {
		return 0, err
	}
	defer func() {
		SqliteClose(db)
	}()
	all := opts.AllRepos
	if query && exists && repo != nil {
		known := wsQueryHasRepo(db, repo.RepoKey)
		if !known && opts.DB != nil {
			all = true
		} else if !opts.NoSync {
			if err := wsQueryRefreshIndex(h, db, *repo, fast, known); err != nil {
				return 0, err
			}
		}
	}
	if all {
		repo = nil
	}
	hits, err := wsHits(db, term, repo, opts.Limit)
	if err != nil {
		return 0, err
	}
	return 0, wsQueryPrint(h, opts, term, hits)
}

func wsQueryCreateIndex(h *Host, file string, repo *WsRepo, fast WsOpts) error {
	if repo == nil {
		return DbError{Message: "index DB does not exist: " + file}
	}
	db, err := wsOpen(h, file, false)
	if err != nil {
		return err
	}
	defer SqliteClose(db)
	_, err = wsSync(h, db, *repo, fast)
	return err
}

func wsQueryRefreshIndex(h *Host, db int, repo WsRepo, fast WsOpts, known bool) (err error) {
	if !known {
		_, err = wsSync(h, db, repo, fast)
		return err
	}
	plan, err := wsPrepareIndex(h, db, repo)
	if err != nil {
		return err
	}
	if err := execute(db, "BEGIN IMMEDIATE"); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = execute(db, "ROLLBACK")
		}
	}()
	files, err := wsApplyIndex(db, repo, plan)
	if err != nil {
		return err
	}
	if err := wsUpdateCounts(h, db, repo, files); err != nil {
		return err
	}
	return execute(db, "COMMIT")
}
