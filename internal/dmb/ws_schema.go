package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type WsRepo struct {
	RepoKey       string
	Name          string
	CheckoutRoot  string
	WorktreeKey   string
	MainCheckout  string
	CommonDir     string
	RemoteURL     string
	RemoteSlug    string
	CurrentBranch string
	DefaultBranch string
}

type WsFiles struct {
	FilesIndexed  int
	FilesSkipped  int
	FilesFiltered int
	FilesRemoved  int
	TotalFiles    int
	TotalSymbols  int
}

func wsNow(h *Host) float64 {
	return boardNow(h)
}

func wsOpen(h *Host, path string, readonly bool) (_ int, err error) {
	if !readonly {
		dir, _ := rt.ParentPathIn(rt.HostFlavor(), path)
		if dir != "" {
			if strings.HasSuffix(rt.Replace(dir, "\\", "/"), "/.scratch") {
				v, err := rt.ParentPathIn(rt.HostFlavor(), dir)
				if err != nil {
					v = "."
				}
				_, _ = scratchDir(h, v)
			}
			if err := h.Fs.MakeDirAll(dir); err != nil {
				return 0, DbError{Message: "create db dir " + dir + " failed"}
			}
		}
	}
	db, err := openDB(path, readonly)
	if err != nil {
		return 0, err
	}
	defer func() {
		if err != nil {
			SqliteClose(db)
		}
	}()
	if err := execute(db, "PRAGMA busy_timeout=5000"); err != nil {
		return 0, err
	}
	if readonly {
		if err := execute(db, "PRAGMA query_only=ON; PRAGMA mmap_size=0;"); err != nil {
			return 0, err
		}
		return db, nil
	}
	if err := execute(db, "PRAGMA auto_vacuum=INCREMENTAL; PRAGMA journal_mode=WAL; PRAGMA synchronous=NORMAL; PRAGMA mmap_size=0; PRAGMA foreign_keys=ON;"); err != nil {
		return 0, err
	}
	if err := execute(db, "BEGIN IMMEDIATE"); err != nil {
		return 0, err
	}
	defer func() {
		if err != nil {
			_ = execute(db, "ROLLBACK")
		}
	}()
	v, err := scalar(db, "SELECT count(*) FROM pragma_table_info('files')")
	if err != nil {
		return 0, err
	}
	if v > 0 {
		v2, err := scalar(db, "SELECT count(*) FROM pragma_table_info('files') WHERE name='worktree_key'")
		if err != nil {
			return 0, err
		}
		if v2 == 0 {
			if err := execute(db, "DROP TRIGGER IF EXISTS symbols_ai; DROP TRIGGER IF EXISTS symbols_ad; DROP TRIGGER IF EXISTS symbols_au; DROP TABLE IF EXISTS symbols_fts; DROP TABLE IF EXISTS symbols; DROP TABLE IF EXISTS files;"); err != nil {
				return 0, err
			}
		}
	}
	if err := execute(db, "CREATE TABLE IF NOT EXISTS meta (\n    key TEXT PRIMARY KEY,\n    value TEXT NOT NULL\n);"); err != nil {
		return 0, err
	}
	if err := execute(db, `CREATE TABLE IF NOT EXISTS repos (
    repo_key TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    main_checkout TEXT NOT NULL,
    common_dir TEXT NOT NULL,
    remote_url TEXT NOT NULL DEFAULT '',
    remote_slug TEXT NOT NULL DEFAULT '',
    default_branch TEXT NOT NULL DEFAULT '',
    last_sync_ts REAL NOT NULL DEFAULT 0,
    last_pr_sync_ts REAL NOT NULL DEFAULT 0,
    file_count INTEGER NOT NULL DEFAULT 0,
    symbol_count INTEGER NOT NULL DEFAULT 0
);`); err != nil {
		return 0, err
	}
	if err := execute(db, `CREATE TABLE IF NOT EXISTS files (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    repo_key TEXT NOT NULL REFERENCES repos(repo_key) ON DELETE CASCADE,
    worktree_key TEXT NOT NULL DEFAULT '',
    rel_path TEXT NOT NULL,
    mtime_ns INTEGER NOT NULL,
    size INTEGER NOT NULL,
    lang TEXT NOT NULL,
    role TEXT NOT NULL,
    blob_sha TEXT NOT NULL DEFAULT '',
    UNIQUE(repo_key, worktree_key, rel_path)
);
CREATE INDEX IF NOT EXISTS idx_files_repo_role ON files(repo_key, worktree_key, role);`); err != nil {
		return 0, err
	}
	if err := execute(db, `CREATE TABLE IF NOT EXISTS worktree_deleted (
    repo_key TEXT NOT NULL REFERENCES repos(repo_key) ON DELETE CASCADE,
    worktree_key TEXT NOT NULL,
    rel_path TEXT NOT NULL,
    PRIMARY KEY (repo_key, worktree_key, rel_path)
);`); err != nil {
		return 0, err
	}
	if err := execute(db, `CREATE TABLE IF NOT EXISTS symbols (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    file_id INTEGER NOT NULL REFERENCES files(id) ON DELETE CASCADE,
    repo_key TEXT NOT NULL REFERENCES repos(repo_key) ON DELETE CASCADE,
    worktree_key TEXT NOT NULL DEFAULT '',
    rel_path TEXT NOT NULL,
    name TEXT NOT NULL,
    kind TEXT NOT NULL,
    line INTEGER NOT NULL,
    signature TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_symbols_file ON symbols(file_id);
CREATE INDEX IF NOT EXISTS idx_symbols_repo_wt ON symbols(repo_key, worktree_key);`); err != nil {
		return 0, err
	}
	if err := execute(db, `CREATE VIRTUAL TABLE IF NOT EXISTS symbols_fts USING fts5(
    name,
    signature,
    rel_path,
    content='symbols',
    content_rowid='id'
);`); err != nil {
		return 0, err
	}
	if err := execute(db, "CREATE TRIGGER IF NOT EXISTS symbols_ai AFTER INSERT ON symbols BEGIN\n    INSERT INTO symbols_fts(rowid, name, signature, rel_path)\n    VALUES (new.id, new.name, new.signature, new.rel_path);\nEND;"); err != nil {
		return 0, err
	}
	if err := execute(db, "CREATE TRIGGER IF NOT EXISTS symbols_ad AFTER DELETE ON symbols BEGIN\n    INSERT INTO symbols_fts(symbols_fts, rowid, name, signature, rel_path)\n    VALUES ('delete', old.id, old.name, old.signature, old.rel_path);\nEND;"); err != nil {
		return 0, err
	}
	if err := execute(db, `CREATE TRIGGER IF NOT EXISTS symbols_au AFTER UPDATE ON symbols BEGIN
    INSERT INTO symbols_fts(symbols_fts, rowid, name, signature, rel_path)
    VALUES ('delete', old.id, old.name, old.signature, old.rel_path);
    INSERT INTO symbols_fts(rowid, name, signature, rel_path)
    VALUES (new.id, new.name, new.signature, new.rel_path);
END;`); err != nil {
		return 0, err
	}
	if err := execute(db, `CREATE TABLE IF NOT EXISTS workspaces (
    worktree_key TEXT PRIMARY KEY,
    repo_key TEXT NOT NULL REFERENCES repos(repo_key) ON DELETE CASCADE,
    path TEXT NOT NULL,
    branch TEXT NOT NULL DEFAULT '',
    head_sha TEXT NOT NULL DEFAULT '',
    is_main INTEGER NOT NULL DEFAULT 0,
    is_detached INTEGER NOT NULL DEFAULT 0,
    is_dirty INTEGER NOT NULL DEFAULT 0,
    dirty_count INTEGER NOT NULL DEFAULT 0,
    source TEXT NOT NULL DEFAULT 'git',
    orca_id TEXT NOT NULL DEFAULT '',
    orca_name TEXT NOT NULL DEFAULT '',
    orca_host TEXT NOT NULL DEFAULT '',
    orca_status TEXT NOT NULL DEFAULT '',
    updated_at REAL NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_workspaces_repo ON workspaces(repo_key);
CREATE INDEX IF NOT EXISTS idx_workspaces_branch ON workspaces(repo_key, branch);`); err != nil {
		return 0, err
	}
	if err := execute(db, `CREATE TABLE IF NOT EXISTS prs (
    repo_key TEXT NOT NULL REFERENCES repos(repo_key) ON DELETE CASCADE,
    number INTEGER NOT NULL,
    title TEXT NOT NULL,
    head_branch TEXT NOT NULL DEFAULT '',
    base_branch TEXT NOT NULL DEFAULT '',
    state TEXT NOT NULL DEFAULT 'OPEN',
    is_draft INTEGER NOT NULL DEFAULT 0,
    merge_state TEXT NOT NULL DEFAULT '',
    review_decision TEXT NOT NULL DEFAULT '',
    checks_summary TEXT NOT NULL DEFAULT '',
    url TEXT NOT NULL DEFAULT '',
    updated_at TEXT NOT NULL DEFAULT '',
    synced_at REAL NOT NULL DEFAULT 0,
    PRIMARY KEY (repo_key, number)
);
CREATE INDEX IF NOT EXISTS idx_prs_branch ON prs(repo_key, head_branch);`); err != nil {
		return 0, err
	}
	if err := execute(db, `CREATE TABLE IF NOT EXISTS project_state (
    repo_key TEXT NOT NULL REFERENCES repos(repo_key) ON DELETE CASCADE,
    worktree_key TEXT NOT NULL DEFAULT '',
    state_key TEXT NOT NULL,
    source_kind TEXT NOT NULL,
    source_path TEXT NOT NULL,
    product TEXT NOT NULL DEFAULT '',
    active_sprint INTEGER,
    passed_slices INTEGER NOT NULL DEFAULT 0,
    active_slices INTEGER NOT NULL DEFAULT 0,
    total_slices INTEGER NOT NULL DEFAULT 0,
    deferred_count INTEGER NOT NULL DEFAULT 0,
    pending_inventory INTEGER NOT NULL DEFAULT 0,
    sme_gate_blocked INTEGER NOT NULL DEFAULT 0,
    last_exit_code INTEGER,
    last_exit_reason TEXT NOT NULL DEFAULT '',
    updated_at REAL NOT NULL DEFAULT 0,
    PRIMARY KEY (repo_key, worktree_key, state_key)
);
CREATE INDEX IF NOT EXISTS idx_project_state_repo ON project_state(repo_key);`); err != nil {
		return 0, err
	}
	if err := execute(db, "INSERT OR REPLACE INTO meta(key,value) VALUES('schema_version','2'); COMMIT"); err != nil {
		return 0, err
	}
	return db, nil
}

func wsUpsertRepo(h *Host, db int, repo WsRepo, touch bool) error {
	var now float64
	if touch {
		now = wsNow(h)
	} else {
		now = 0.0
	}
	if err := executeBound(db, "INSERT INTO repos(repo_key,name,main_checkout,common_dir,remote_url,remote_slug,default_branch,last_sync_ts) VALUES(?,?,?,?,?,?,?,?) ON CONFLICT(repo_key) DO UPDATE SET name=excluded.name,main_checkout=excluded.main_checkout,common_dir=excluded.common_dir,remote_url=excluded.remote_url,remote_slug=excluded.remote_slug,default_branch=excluded.default_branch,last_sync_ts=CASE WHEN excluded.last_sync_ts>0 THEN excluded.last_sync_ts ELSE repos.last_sync_ts END", []Param{ParamText{repo.RepoKey}, ParamText{repo.Name}, ParamText{wsDisplay(repo.MainCheckout)}, ParamText{wsDisplay(repo.CommonDir)}, ParamText{repo.RemoteURL}, ParamText{repo.RemoteSlug}, ParamText{repo.DefaultBranch}, ParamReal{now}}); err != nil {
		return err
	}
	return nil
}
