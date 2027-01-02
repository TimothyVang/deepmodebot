package dmb

import (
	"github.com/TimothyVang/deepmodebot/internal/jsonx"
)

const wsStateJSON string = `json_object(
    'repo_key',s.repo_key,'worktree_key',s.worktree_key,'state_key',s.state_key,
    'source_kind',s.source_kind,'source_path',s.source_path,'product',s.product,
    'active_sprint',s.active_sprint,'passed_slices',s.passed_slices,
    'active_slices',s.active_slices,'total_slices',s.total_slices,
    'deferred_count',s.deferred_count,'pending_inventory',s.pending_inventory,
    'sme_gate_blocked',s.sme_gate_blocked,'last_exit_code',s.last_exit_code,
    'last_exit_reason',s.last_exit_reason,'updated_at',s.updated_at)`

func wsCollectRows(db int, sql string, key *string) ([]jsonx.Value, error) {
	var filter Param
	if key != nil {
		filter = ParamText{*key}
	} else {
		filter = ParamNull{}
	}
	stmt, err := prepareBound(db, sql, []Param{filter})
	if err != nil {
		return nil, err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	var rows []jsonx.Value
	for {
		v, err := nextRow(db, stmt)
		if err != nil {
			return nil, err
		}
		if !v {
			break
		}
		row, err := jsonx.Parse(columnText(stmt, 0))
		if err != nil {
			return nil, DbError{Message: "Invalid workspace map row"}
		}
		rows = append(rows, row)
	}
	return rows, nil
}

func wsCollectStates(db int, key *string) ([]jsonx.Value, error) {
	v, err := wsCollectRows(db, "SELECT "+wsStateJSON+" FROM project_state s WHERE ?1 IS NULL OR s.repo_key=?1 ORDER BY s.updated_at DESC,s.source_path", key)
	if err != nil {
		return nil, err
	}
	return v, nil
}

func wsCollectWorkspaces(db int, key *string) ([]jsonx.Value, error) {
	// Re-tag JSON after crossing a subquery boundary so nested rows stay objects.
	sql := `SELECT json_object(
        'worktree_key',w.worktree_key,'repo_key',w.repo_key,'path',w.path,
        'branch',w.branch,'head_sha',w.head_sha,'is_main',w.is_main,
        'is_detached',w.is_detached,'is_dirty',w.is_dirty,'dirty_count',w.dirty_count,
        'source',w.source,'orca_id',w.orca_id,'orca_name',w.orca_name,
        'orca_host',w.orca_host,'orca_status',w.orca_status,
        'updated_at',w.updated_at,'repo_name',r.name,
        'pr',json((SELECT json_object('number',p.number,'title',p.title,
            'merge_state',p.merge_state,'checks_summary',p.checks_summary,
            'is_draft',json(CASE WHEN p.is_draft THEN 'true' ELSE 'false' END),'url',p.url)
            FROM prs p WHERE p.repo_key=w.repo_key AND w.branch<>'' AND p.head_branch=w.branch
            ORDER BY p.number DESC LIMIT 1)),
        'project_state',json((SELECT json_group_array(json(item)) FROM
            (SELECT `
	sql += wsStateJSON
	sql += ` AS item FROM project_state s
             WHERE s.repo_key=w.repo_key AND s.worktree_key=w.worktree_key
             ORDER BY s.updated_at DESC,s.source_path))))
        FROM workspaces w JOIN repos r ON r.repo_key=w.repo_key
        WHERE ?1 IS NULL OR w.repo_key=?1
        ORDER BY r.name,w.is_main DESC,w.is_detached,w.path`
	v, err := wsCollectRows(db, sql, key)
	if err != nil {
		return nil, err
	}
	return v, nil
}

func wsCollectPrs(db int, key *string) ([]jsonx.Value, error) {
	sql := `SELECT json_object(
        'repo_key',p.repo_key,'number',p.number,'title',p.title,
        'head_branch',p.head_branch,'base_branch',p.base_branch,'state',p.state,
        'is_draft',p.is_draft,'merge_state',p.merge_state,'review_decision',p.review_decision,
        'checks_summary',p.checks_summary,'url',p.url,'updated_at',p.updated_at,
        'synced_at',p.synced_at,'repo_name',r.name,'worktree_path',w.path,
        'worktree_dirty',json(CASE WHEN w.is_dirty IS NULL THEN NULL WHEN w.is_dirty THEN 'true' ELSE 'false' END))
        FROM prs p JOIN repos r ON r.repo_key=p.repo_key
        LEFT JOIN workspaces w ON w.worktree_key=(
            SELECT t.worktree_key FROM workspaces t
            WHERE t.repo_key=p.repo_key AND p.head_branch<>'' AND t.branch=p.head_branch
            ORDER BY t.is_main DESC,t.path LIMIT 1)
        WHERE ?1 IS NULL OR p.repo_key=?1 ORDER BY r.name,p.number DESC`
	v, err := wsCollectRows(db, sql, key)
	if err != nil {
		return nil, err
	}
	return v, nil
}

func wsRoles(db int, repo WsRepo, role string) ([]string, error) {
	var order string
	if role == "verify-skill" {
		order = "rel_path"
	} else {
		order = "length(rel_path),rel_path"
	}
	values := []Param{ParamText{repo.RepoKey}, ParamText{role}}
	sql := "SELECT rel_path FROM files f WHERE f.repo_key=?1 AND f.role=?2 AND "
	if repo.WorktreeKey == repo.RepoKey {
		sql += "f.worktree_key=''"
	} else {
		values = append(values, ParamText{repo.WorktreeKey})
		sql += `(f.worktree_key=?3 OR (f.worktree_key=''
            AND NOT EXISTS (SELECT 1 FROM files o WHERE o.repo_key=f.repo_key
                AND o.worktree_key=?3 AND o.rel_path=f.rel_path)
            AND NOT EXISTS (SELECT 1 FROM worktree_deleted d WHERE d.repo_key=f.repo_key
                AND d.worktree_key=?3 AND d.rel_path=f.rel_path)))`
	}
	sql += (" ORDER BY " + order + " LIMIT 8")
	stmt, err := prepareBound(db, sql, values)
	if err != nil {
		return nil, err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	var result []string
	for {
		v, err := nextRow(db, stmt)
		if err != nil {
			return nil, err
		}
		if !v {
			break
		}
		result = append(result, columnText(stmt, 0))
	}
	return result, nil
}
