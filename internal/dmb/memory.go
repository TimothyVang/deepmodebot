package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func projectRoot(h *Host, root string) (string, error) {
	path, err := realPath(h, root)
	if err != nil {
		return "", err
	}
	if slices.Contains(rt.Split(rt.Replace(path, "\\", "/"), "/"), ".scratch") {
		gitfile := rt.JoinPath(path, ".git")
		v, err := h.Fs.Exists(gitfile)
		if err != nil {
			return "", err
		}
		ok := !v
		if !ok {
			v2, err := h.Fs.Stat(gitfile)
			if err != nil {
				return "", err
			}
			ok = v2.Kind != sys.KindFile
		}
		if ok {
			return path, nil
		}
	}
	cmd := sys.NewCommand("git")
	cmd.Args = []string{"-C", path, "rev-parse", "--path-format=absolute", "--git-common-dir"}
	output, err := h.Process.Run(cmd)
	if err != nil {
		return path, nil
	}
	common := rt.Replace(rt.Trim(output.Stdout), "\\", "/")
	if strings.HasSuffix(common, "/.git") {
		v2, err := rt.ParentPath(common)
		if err != nil {
			v2 = path
		}
		v3, err := realPath(h, v2)
		if err != nil {
			return "", err
		}
		return v3, nil
	}
	return path, nil
}

func scratchDir(h *Host, root string) (string, error) {
	dir := rt.JoinPath(root, ".scratch")
	v, err := h.Fs.Exists(dir)
	if err != nil {
		return "", err
	}
	if v {
		v2, err := h.Fs.Lstat(dir)
		if err != nil {
			return "", err
		}
		if v2.Kind == sys.KindSymlink {
			return "", DbError{Message: "refusing symlinked .scratch dir: " + dir}
		}
	}
	if err := h.Fs.MakeDirAll(dir); err != nil {
		return "", err
	}
	ignore := rt.JoinPath(dir, ".gitignore")
	v3, err := h.Fs.Exists(ignore)
	if err != nil {
		return "", err
	}
	if !v3 {
		var out string
		leave, err := func() (leave bool, err error) {
			fd, err := h.Fs.Open(ignore, sys.OpenCreateNew)
			if err != nil {
				if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.Exists {
					out = dir
					return true, nil
				}
				errValue := err.(sys.IoError)
				return false, errValue
			}
			defer func() {
				_ = h.Fs.Close(fd)
			}()
			if err := h.Fs.WriteAll(fd, []byte("*\n")); err != nil {
				return false, err
			}
			return false, nil
		}()
		if err != nil {
			return "", err
		}
		if leave {
			return out, nil
		}
	}
	return dir, nil
}

func memoryPath(h *Host, root string) (string, error) {
	base, err := projectRoot(h, root)
	if err != nil {
		return "", err
	}
	v, err := scratchDir(h, base)
	if err != nil {
		return "", err
	}
	path := nativeJoin(v, "deepmode-memory.db")
	v2, err := h.Fs.Exists(path)
	if err != nil {
		return "", err
	}
	if v2 {
		v3, err := h.Fs.Lstat(path)
		if err != nil {
			return "", err
		}
		if v3.Kind == sys.KindSymlink {
			return "", DbError{Message: "refusing symlinked memory DB: " + path}
		}
	}
	return path, nil
}

func initSchema(db int) (err error) {
	if err := execute(db, "PRAGMA auto_vacuum=INCREMENTAL; PRAGMA journal_mode=WAL; PRAGMA synchronous=NORMAL; PRAGMA temp_store=MEMORY; PRAGMA foreign_keys=ON;"); err != nil {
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
	if err := execute(db, memorySchema); err != nil {
		return err
	}
	v, err := scalar(db, "SELECT COUNT(*) FROM sqlite_master WHERE type='trigger' AND name='memories_au' AND upper(sql) NOT LIKE '%AFTER UPDATE OF%'")
	if err != nil {
		return err
	}
	if v > 0 {
		if err := execute(db, updateTrigger); err != nil {
			return err
		}
	}
	v2, err := scalar(db, "SELECT COUNT(*) FROM pragma_table_info('memory_audit') WHERE name='override_digest'")
	if err != nil {
		return err
	}
	if v2 > 0 {
		if err := execute(db, auditMigration); err != nil {
			return err
		}
	}
	if err := execute(db, "INSERT OR IGNORE INTO kv_meta(k,v) VALUES('schema_version','1'); COMMIT"); err != nil {
		return err
	}
	return nil
}

type MemoryStats struct {
	Records int64
	Tokens  int64
	Kinds   rt.Map[string, int64]
	Expired int64
	Trimmed int64
}

func readStats(db int, stats *MemoryStats) error {
	stmt, err := prepare(db, "SELECT kind, COUNT(*), SUM(tokens_est) FROM memories GROUP BY kind ORDER BY kind")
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
		count := SqliteNumber(stmt, 1)
		stats.Records += count
		stats.Tokens += SqliteNumber(stmt, 2)
		stats.Kinds.Insert(columnText(stmt, 0), count)
	}
	return nil
}

func compactDB(db int, limit int64, stats *MemoryStats) (err error) {
	if err := execute(db, "BEGIN IMMEDIATE"); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = execute(db, "ROLLBACK")
		}
	}()
	if err := execute(db, "DELETE FROM memories WHERE expires_at IS NOT NULL AND expires_at <= (julianday('now')-2440587.5)*86400.0"); err != nil {
		return err
	}
	stats.Expired = int64(SqliteChanges(db))
	total, err := scalar(db, "SELECT COUNT(*) FROM memories")
	if err != nil {
		return err
	}
	if total > limit {
		excess := total - max(0, limit)
		if err := execute(db, "DELETE FROM memories WHERE id IN (SELECT id FROM memories WHERE priority > 0 ORDER BY priority DESC, last_accessed ASC LIMIT "+strconv.FormatInt(excess, 10)+")"); err != nil {
			return err
		}
		stats.Trimmed = int64(SqliteChanges(db))
	}
	stats.Records = total - stats.Trimmed
	if err := execute(db, "COMMIT"); err != nil {
		return err
	}
	_ = execute(db, "PRAGMA incremental_vacuum; PRAGMA wal_checkpoint(TRUNCATE); PRAGMA optimize;")
	return nil
}

func memoryDB(path, action string, limit int64, stats *MemoryStats) error {
	db, err := openDB(path, action == "stats")
	if err != nil {
		return err
	}
	defer func() {
		SqliteClose(db)
	}()
	if err := execute(db, "PRAGMA busy_timeout=5000; PRAGMA mmap_size=0; PRAGMA cache_size=-8000;"); err != nil {
		return err
	}
	if action == "stats" {
		if err := execute(db, "PRAGMA query_only=ON"); err != nil {
			return err
		}
		if err := readStats(db, stats); err != nil {
			return err
		}
	} else {
		if err := initSchema(db); err != nil {
			return err
		}
		if action == "compact" {
			if err := compactDB(db, limit, stats); err != nil {
				return err
			}
		}
	}
	return nil
}

func memoryReport(h *Host, action, root string, limit int64, json bool) (string, error) {
	path, err := memoryPath(h, root)
	if err != nil {
		return "", err
	}
	exists, err := h.Fs.Exists(path)
	if err != nil {
		return "", err
	}
	stats := MemoryStats{Kinds: rt.Map[string, int64]{}}
	size := 0
	if exists || action == "init" {
		if err := memoryDB(path, action, limit, &stats); err != nil {
			return "", err
		}
		v, err := h.Fs.Stat(path)
		if err != nil {
			return "", err
		}
		size = v.Len
	}
	if !json {
		switch action {
		case "init":
			return "initialized " + path, nil
		case "compact":
			return "compacted " + path + ": " + strconv.FormatInt(stats.Records, 10) + " records (" + strconv.Itoa(size) + " B)", nil
		default:
			return strconv.FormatInt(stats.Records, 10) + " records, " + strconv.Itoa(size) + " B (" + path + ")", nil
		}
	}
	file := jsonx.Encode(path)
	var raw string
	switch action {
	case "init":
		raw = "{\"bytes\":" + strconv.Itoa(size) + ",\"db\":" + file + ",\"initialized\":true}"
	case "compact":
		raw = "{\"bytes\":" + strconv.Itoa(size) + ",\"db\":" + file + ",\"expired_removed\":" + strconv.FormatInt(stats.Expired, 10) + ",\"remaining\":" + strconv.FormatInt(stats.Records, 10) + ",\"trimmed\":" + strconv.FormatInt(stats.Trimmed, 10) + "}"
	default:
		if exists {
			raw = "{\"by_kind\":" + jsonx.Encode(stats.Kinds) + ",\"bytes\":" + strconv.Itoa(size) + ",\"db\":" + file + `,"exists":true,"records":` + strconv.FormatInt(stats.Records, 10) + ",\"total_tokens_est\":" + strconv.FormatInt(stats.Tokens, 10) + "}"
		} else {
			raw = `{"bytes":0,"db":` + file + `,"exists":false,"records":0}`
		}
	}
	v2, err := jsonx.Pretty(raw)
	if err != nil {
		v2 = raw
	}
	return v2, nil
}
