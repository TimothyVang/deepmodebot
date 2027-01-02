package dmb

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type WsPrs interface{ isWsPrs() }

type WsPrsCached struct{ Value int }
type WsPrsFresh struct {
	Items jsonx.Value
	Now   float64
}

func (WsPrsCached) isWsPrs() {}
func (WsPrsFresh) isWsPrs()  {}

func wsPrChecks(items jsonx.Value) string {
	if !items.IsList() {
		return ""
	}
	failed := 0
	passed := 0
	pending := 0
	for i := range items.Len() {
		found := items.LookupAt(i)
		if found == nil {
			continue
		}
		if !found.IsObject() {
			continue
		}
		conclusion, ok := found.Get("conclusion")
		if !ok {
			v, _ := found.Get("state")
			conclusion = v
		}
		subject := rt.AsciiUpper(rt.Or(conclusion.AsString(), ""))
		switch subject {
		case "SUCCESS", "NEUTRAL", "SKIPPED":
			passed++
		case "FAILURE", "ERROR", "TIMED_OUT", "CANCELLED", "ACTION_REQUIRED", "STARTUP_FAILURE":
			failed++
		default:
			pending++
		}
	}
	var parts []string
	if failed > 0 {
		parts = append(parts, "fail:"+strconv.Itoa(failed))
	}
	if pending > 0 {
		parts = append(parts, "pending:"+strconv.Itoa(pending))
	}
	if passed > 0 {
		parts = append(parts, "pass:"+strconv.Itoa(passed))
	}
	return strings.Join(parts, ",")
}

func wsPrCached(db int, key string) (WsPrs, error) {
	stmt, err := prepareBound(db, "SELECT count(*) FROM prs WHERE repo_key=?1", []Param{ParamText{key}})
	if err != nil {
		return nil, err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	v, err := nextRow(db, stmt)
	if err != nil {
		return nil, err
	}
	if !v {
		return nil, DbError{Message: "Expected cached pull request count"}
	}
	return WsPrsCached{int(SqliteNumber(stmt, 0))}, nil
}

func wsPrLastSync(db int, key string) (float64, error) {
	stmt, err := prepareBound(db, "SELECT last_pr_sync_ts FROM repos WHERE repo_key=?1", []Param{ParamText{key}})
	if err != nil {
		return 0, err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	v, err := nextRow(db, stmt)
	if err != nil {
		return 0, err
	}
	if v {
		return SqliteReal(stmt, 0), nil
	}
	return 0.0, nil
}

// Run gh outside the write transaction. Only a valid array may replace the cache.
func wsPreparePrs(h *Host, db int, repo WsRepo, offline, force bool) (WsPrs, error) {
	key := repo.RepoKey
	if offline || repo.RemoteURL == "" {
		v, err := wsPrCached(db, key)
		if err != nil {
			return nil, err
		}
		return v, nil
	}
	gh := harnessPath(h, "gh")
	if gh == "" {
		v, err := wsPrCached(db, key)
		if err != nil {
			return nil, err
		}
		return v, nil
	}
	now := wsNow(h)
	last, _ := wsPrLastSync(db, key)
	if !force && last > 0.0 && now-last < 180.0 {
		v2, err := wsPrCached(db, key)
		if err != nil {
			return nil, err
		}
		return v2, nil
	}
	cmd := sys.NewCommand(gh)
	cmd.Cwd = repo.CheckoutRoot
	cmd.Args = []string{"pr", "list", "--author", "@me", "--state", "open", "--limit", "50", "--json", "number,title,headRefName,baseRefName,state,isDraft,mergeStateStatus,reviewDecision,url,updatedAt,statusCheckRollup"}
	result := rt.Try(h.Process.Run(cmd)).Option()
	if result == nil {
		v3, err := wsPrCached(db, key)
		if err != nil {
			return nil, err
		}
		return v3, nil
	}
	items, err := jsonx.Parse(result.Stdout)
	if err != nil {
		v4, err := wsPrCached(db, key)
		if err != nil {
			return nil, err
		}
		return v4, nil
	}
	if !items.IsList() {
		v5, err := wsPrCached(db, key)
		if err != nil {
			return nil, err
		}
		return v5, nil
	}
	return WsPrsFresh{Items: items, Now: now}, nil
}

func wsPrField(pr jsonx.Value, name, fallback string) string {
	found := pr.Lookup(name)
	if found == nil {
		return fallback
	}
	return rt.Or(found.AsString(), fallback)
}

func wsApplyPrs(db int, repo WsRepo, plan WsPrs) (int, bool, error) {
	switch kind := plan.(type) {
	case WsPrsCached:
		return kind.Value, true, nil
	case WsPrsFresh:
		v, err := wsReplacePrs(db, repo.RepoKey, kind.Items, kind.Now)
		if err != nil {
			return 0, false, err
		}
		return v, false, nil
	default:
		panic("unreachable")
	}
}

func wsReplacePrs(db int, key string, items jsonx.Value, now float64) (int, error) {
	var seen rt.Set[int64]
	for i := range items.Len() {
		found := items.LookupAt(i)
		if found == nil {
			continue
		}
		v, _ := found.Get("number")
		found2 := v.AsInt64()
		if found2 == nil {
			continue
		}
		seen.Insert(*found2)
		title := capSignature(wsPrField(*found, "title", ""), 120)
		var draft int64
		v2, _ := found.Get("isDraft")
		if rt.Or(v2.AsBool(), false) {
			draft = 1
		} else {
			draft = 0
		}
		v3, _ := found.Get("statusCheckRollup")
		checks := wsPrChecks(v3)
		if err := executeBound(db, `INSERT INTO prs(
            repo_key,number,title,head_branch,base_branch,state,is_draft,merge_state,
            review_decision,checks_summary,url,updated_at,synced_at
        ) VALUES(?1,?2,?3,?4,?5,?6,?7,?8,?9,?10,?11,?12,?13)
        ON CONFLICT(repo_key,number) DO UPDATE SET
            title=excluded.title,head_branch=excluded.head_branch,base_branch=excluded.base_branch,
            state=excluded.state,is_draft=excluded.is_draft,merge_state=excluded.merge_state,
            review_decision=excluded.review_decision,checks_summary=excluded.checks_summary,
            url=excluded.url,updated_at=excluded.updated_at,synced_at=excluded.synced_at`, []Param{ParamText{key}, ParamInteger{*found2}, ParamText{title}, ParamText{wsPrField(*found, "headRefName", "")}, ParamText{wsPrField(*found, "baseRefName", "")}, ParamText{wsPrField(*found, "state", "OPEN")}, ParamInteger{draft}, ParamText{wsPrField(*found, "mergeStateStatus", "")}, ParamText{wsPrField(*found, "reviewDecision", "")}, ParamText{checks}, ParamText{wsPrField(*found, "url", "")}, ParamText{wsPrField(*found, "updatedAt", "")}, ParamReal{now}}); err != nil {
			return 0, err
		}
	}
	var stale []int64
	{
		err := func() (err error) {
			stmt, err := prepareBound(db, "SELECT number FROM prs WHERE repo_key=?1", []Param{ParamText{key}})
			if err != nil {
				return err
			}
			defer func() {
				SqliteFinalize(stmt)
			}()
			for {
				v, err := nextRow(db, stmt)
				if err != nil {
					return err
				}
				if !v {
					break
				}
				number := SqliteNumber(stmt, 0)
				if !seen.Has(number) {
					stale = append(stale, number)
				}
			}
			return nil
		}()
		if err != nil {
			return 0, err
		}
	}
	for _, number := range stale {
		if err := executeBound(db, "DELETE FROM prs WHERE repo_key=?1 AND number=?2", []Param{ParamText{key}, ParamInteger{number}}); err != nil {
			return 0, err
		}
	}
	if err := executeBound(db, "UPDATE repos SET last_pr_sync_ts=?1 WHERE repo_key=?2", []Param{ParamReal{now}, ParamText{key}}); err != nil {
		return 0, err
	}
	return seen.Len(), nil
}
