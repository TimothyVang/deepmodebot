package dmb

import (
	"math"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func queryBoosts(db int, query string) (rt.Map[int64, float64], error) {
	var boosts rt.Map[int64, float64]
	if query == "" {
		return boosts, nil
	}
	sql := "SELECT rowid, bm25(memories_fts, 3.0, 1.5, 2.0, 1.0) AS rank FROM memories_fts WHERE memories_fts MATCH ?1 ORDER BY rank LIMIT 120"
	stmt, err := prepareBound(db, sql, []Param{ParamText{query}})
	if err != nil {
		return rt.Map[int64, float64]{}, err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	for {
		v, err := nextRow(db, stmt)
		if err != nil {
			return rt.Map[int64, float64]{}, err
		}
		if !v {
			break
		}
		rank := math.Abs(SqliteReal(stmt, 1))
		v3 := SqliteNumber(stmt, 0)
		var v2 float64
		if rank < 4.0 {
			v2 = rank
		} else {
			v2 = 4.0
		}
		boosts.Insert(v3, 1.5+v2)
	}
	return boosts, nil
}

// Gather candidates before applying approval and note screening. A query
// without a hit still includes pinned records, subject to the kind filter.
func memoryCandidates(db int, query, kind string, now float64) ([]MemoryRow, error) {
	terms := ftsQuery(query)
	boosts, _ := queryBoosts(db, terms)
	var sql strings.Builder
	sql.WriteString("SELECT id, key, kind, priority, content, tags, source, tokens_est, hits, updated_at FROM memories WHERE (expires_at IS NULL OR expires_at > ?1)")
	params := []Param{ParamReal{now}}
	if !(kind == "") {
		sql.WriteString(" AND kind = ?2")
		params = append(params, ParamText{kind})
	}
	if !(terms == "") {
		sql.WriteString(" AND (priority = 0")
		for _, id := range boosts.Keys() {
			sql.WriteString(" OR id = ?")
			params = append(params, ParamInteger{id})
		}
		sql.WriteString(")")
	}
	stmt, err := prepareBound(db, sql.String(), params)
	if err != nil {
		return nil, err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	var rows []MemoryRow
	for {
		v, err := nextRow(db, stmt)
		if err != nil {
			return nil, err
		}
		if !v {
			break
		}
		id := SqliteNumber(stmt, 0)
		var tags []string
		for _, tag := range rt.Split(columnText(stmt, 5), ",") {
			if !(tag == "") {
				tags = append(tags, tag)
			}
		}
		entry := MemoryEntry{
			Key:       columnText(stmt, 1),
			Kind:      columnText(stmt, 2),
			Priority:  SqliteNumber(stmt, 3),
			Content:   columnText(stmt, 4),
			Tags:      tags,
			Source:    columnText(stmt, 6),
			TokensEst: SqliteNumber(stmt, 7),
		}
		v3 := SqliteNumber(stmt, 8)
		v4 := SqliteReal(stmt, 9)
		v2, _ := boosts.Get(id)
		rows = append(rows, MemoryRow{ID: id, Entry: entry, Hits: v3, UpdatedAt: v4, Boost: v2})
	}
	return rows, nil
}

func touchMemories(db int, ids []int64, now float64) (err error) {
	if len(ids) == 0 {
		return nil
	}
	if err := execute(db, "BEGIN IMMEDIATE"); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = execute(db, "ROLLBACK")
		}
	}()
	for _, id := range ids {
		if err := executeBound(db, "UPDATE memories SET hits = hits + 1, last_accessed = ?1 WHERE id = ?2", []Param{ParamReal{now}, ParamInteger{id}}); err != nil {
			return err
		}
	}
	if err := execute(db, "COMMIT"); err != nil {
		return err
	}
	return nil
}
