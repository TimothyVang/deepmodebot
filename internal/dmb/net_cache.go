package dmb

import (
	"encoding/hex"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const netCacheMaxPayload int = 2097152

const netInstitutionTtl int = 604800

func netCacheKey(source, query string, limit int, peerReviewed bool, since *uint32, institutionIds []string) string {
	ids := slices.Clone(institutionIds)
	rt.Sort(ids)
	normalized := rt.AsciiLower(strings.Join(rt.Fields(query), " "))
	parts := []string{jsonx.Encode(source), jsonx.Encode(normalized), jsonx.Encode(limit), jsonx.Encode(peerReviewed), jsonx.Encode(since), jsonx.Encode(ids)}
	return hex.EncodeToString(rt.SHA256([]byte("[" + strings.Join(parts, ",") + "]")))
}

// Keep the spelling of a supplied directory, including relative path components.
func netCacheJoin(base, name string) string {
	if base == "" {
		return name
	}
	if strings.HasSuffix(base, "/") {
		return base + name
	}
	if sys.Target() == sys.Windows {
		if strings.HasSuffix(base, "\\") || len(base) == 2 && strings.HasSuffix(base, ":") {
			return base + name
		}
		return base + "\\" + name
	}
	return base + "/" + name
}

func netCacheIgnore(h *Host, scratch string) {
	if err := h.Fs.MakeDirAll(scratch); err != nil {
		return
	}
	fd, err := h.Fs.Open(nativeJoin(scratch, ".gitignore"), sys.OpenCreateNew)
	if err != nil {
		return
	}
	defer func() {
		_ = h.Fs.Close(fd)
	}()
	_ = h.Fs.WriteAll(fd, []byte("*\n"))
}

func netCachePath(h *Host, overrideDir *string) string {
	found := overrideDir
	if found == nil {
		found = new(rt.Or(h.Env.Var("DMB_RESEARCH_CACHE_DIR"), ""))
	}
	dir := *found
	if !(dir == "") {
		if cqExt(dir) == ".db" {
			return dir
		}
		return netCacheJoin(dir, "research-cache.db")
	}
	if result := rt.Try(h.Fs.Resolve(".")); result.Err == nil {
		cwd := stripWinNamespace(result.Value)
		scratch := nativeJoin(cwd, ".scratch")
		v, _ := h.Fs.Exists(scratch)
		ok := v
		if !ok {
			v2, _ := h.Fs.Exists(nativeJoin(cwd, ".git"))
			ok = v2
		}
		if ok {
			netCacheIgnore(h, scratch)
			return nativeJoin(scratch, "cache/research-cache.db")
		}
	}
	found2 := h.Env.Var("XDG_CACHE_HOME")
	if found2 == nil {
		found2 = new(rt.Or(h.Env.Var("LOCALAPPDATA"), ""))
	}
	base := *found2
	if !(base == "") {
		return netCacheJoin(netCacheJoin(base, "deepmodebot"), "research-cache.db")
	}
	found3 := h.Env.Var("HOME")
	if found3 == nil {
		found3 = new(rt.Or(h.Env.Var("USERPROFILE"), ""))
	}
	home := *found3
	if !(home == "") {
		return netCacheJoin(netCacheJoin(netCacheJoin(home, ".cache"), "deepmodebot"), "research-cache.db")
	}
	var temp string
	if sys.Target() == sys.Windows {
		found6 := h.Env.Var("TMP")
		if found6 == nil {
			found5 := h.Env.Var("TEMP")
			if found5 == nil {
				found4 := h.Env.Var("USERPROFILE")
				if found4 == nil {
					found4 = new(rt.Or(h.Env.Var("SystemRoot"), "C:\\Windows"))
				}
				found5 = new(*found4)
			}
			found6 = new(*found5)
		}
		temp = *found6
	} else {
		temp = rt.Or(h.Env.Var("TMPDIR"), "/tmp")
	}
	return netCacheJoin(temp, "deepmodebot-research-cache.db")
}

func netCacheNow(h *Host) int64 {
	return max(0, h.Clock.Wall().Ns/1000000000)
}

func netCacheOpen(h *Host, path string) (_ int, err error) {
	parent, _ := rt.ParentPathIn(rt.HostFlavor(), path)
	if !(parent == "") {
		if err := h.Fs.MakeDirAll(parent); err != nil {
			failure := err.(sys.IoError)
			return 0, DbError{Message: gateMapError(failure.Kind)}
		}
	}
	db, err := openDB(path, false)
	if err != nil {
		return 0, err
	}
	defer func() {
		if err != nil {
			SqliteClose(db)
		}
	}()
	if err := execute(db, "PRAGMA busy_timeout=5000; PRAGMA journal_mode=WAL; PRAGMA synchronous=NORMAL; PRAGMA foreign_keys=ON;"); err != nil {
		return 0, err
	}
	if err := execute(db, "CREATE TABLE IF NOT EXISTS research_cache(cache_key TEXT PRIMARY KEY, source TEXT NOT NULL, query TEXT NOT NULL, payload_json TEXT NOT NULL, cached_at_epoch INTEGER NOT NULL, expires_at_epoch INTEGER NOT NULL, hit_count INTEGER NOT NULL DEFAULT 0); CREATE INDEX IF NOT EXISTS research_cache_expiry ON research_cache(expires_at_epoch); CREATE INDEX IF NOT EXISTS research_cache_source ON research_cache(source);"); err != nil {
		return 0, err
	}
	return db, nil
}

func netCacheLoad(db int, key string, now int64) (*jsonx.Value, error) {
	if err := executeBound(db, "DELETE FROM research_cache WHERE cache_key=?1 AND expires_at_epoch<=?2", []Param{ParamText{key}, ParamInteger{now}}); err != nil {
		return nil, err
	}
	raw := ""
	{
		var out *jsonx.Value
		leave, err := func() (leave bool, err error) {
			stmt, err := prepareBound(db, "SELECT payload_json FROM research_cache WHERE cache_key=?1", []Param{ParamText{key}})
			if err != nil {
				return false, err
			}
			defer func() {
				SqliteFinalize(stmt)
			}()
			v, err := nextRow(db, stmt)
			if err != nil {
				return false, err
			}
			if !v {
				out = nil
				return true, nil
			}
			raw = columnText(stmt, 0)
			return false, nil
		}()
		if err != nil {
			return nil, err
		}
		if leave {
			return out, nil
		}
	}
	value, err := jsonx.Parse(raw)
	if err != nil {
		bad := err.(jsonx.Bad)
		return nil, DbError{Message: guardJSONError(raw, bad)}
	}
	if err := executeBound(db, "UPDATE research_cache SET hit_count=hit_count+1 WHERE cache_key=?1", []Param{ParamText{key}}); err != nil {
		return nil, err
	}
	return new(value), nil
}

func netCacheGet(h *Host, path, key string) (*jsonx.Value, error) {
	db, err := netCacheOpen(h, path)
	if err != nil {
		return nil, err
	}
	defer func() {
		SqliteClose(db)
	}()
	v, err := netCacheLoad(db, key, netCacheNow(h))
	if err != nil {
		return nil, err
	}
	return v, nil
}

func netCachePrune(db int, now int64) (int, error) {
	if err := executeBound(db, "DELETE FROM research_cache WHERE expires_at_epoch<=?1", []Param{ParamInteger{now}}); err != nil {
		return 0, err
	}
	return int(SqliteChanges(db)), nil
}

func netCacheClear(db int) (int, error) {
	if err := execute(db, "DELETE FROM research_cache"); err != nil {
		return 0, err
	}
	return int(SqliteChanges(db)), nil
}

type NetCacheEntry struct {
	Key     string
	Source  string
	Query   string
	Payload string
}

func netCacheStore(db int, entry NetCacheEntry, now int64, ttl int) error {
	expiry := now + int64(min(ttl, int(int64(math.MaxInt64)-now)))
	_, _ = netCachePrune(db, now)
	sql := "INSERT INTO research_cache(cache_key,source,query,payload_json,cached_at_epoch,expires_at_epoch) VALUES(?1,?2,?3,?4,?5,?6) ON CONFLICT(cache_key) DO UPDATE SET source=excluded.source,query=excluded.query,payload_json=excluded.payload_json,cached_at_epoch=excluded.cached_at_epoch,expires_at_epoch=excluded.expires_at_epoch"
	if err := executeBound(db, sql, []Param{ParamText{entry.Key}, ParamText{entry.Source}, ParamText{entry.Query}, ParamText{entry.Payload}, ParamInteger{now}, ParamInteger{expiry}}); err != nil {
		return err
	}
	return nil
}

func netCachePut(h *Host, path string, entry NetCacheEntry, ttl int) error {
	if len(entry.Payload) > netCacheMaxPayload {
		return nil
	}
	db, err := netCacheOpen(h, path)
	if err != nil {
		return err
	}
	defer func() {
		SqliteClose(db)
	}()
	if err := netCacheStore(db, entry, netCacheNow(h), ttl); err != nil {
		return err
	}
	return nil
}

func netCacheGetInstitution(h *Host, path, name string) (*jsonx.Value, error) {
	v, err := netCacheGet(h, path, netCacheKey("institution", name, 0, false, nil, []string{}))
	if err != nil {
		return nil, err
	}
	return v, nil
}

func netCachePutInstitution(h *Host, path, name string, value jsonx.Value) error {
	key := netCacheKey("institution", name, 0, false, nil, []string{})
	if err := netCachePut(h, path, NetCacheEntry{Key: key, Source: "institution", Query: name, Payload: value.Encode()}, netInstitutionTtl); err != nil {
		return err
	}
	return nil
}

type NetCacheStats struct {
	TotalEntries   int                 `json:"total_entries,required"`
	ActiveEntries  int                 `json:"active_entries,required"`
	ExpiredEntries int                 `json:"expired_entries,required"`
	TotalHits      int                 `json:"total_hits,required"`
	BySource       rt.Map[string, int] `json:"by_source,required"`
	Path           string              `json:"path,required"`
}

func netCacheStats(db int, path string, now int64) (NetCacheStats, error) {
	sql := "SELECT COUNT(*), COALESCE(SUM(expires_at_epoch>?1),0), COALESCE(SUM(hit_count),0) FROM research_cache"
	stmt, err := prepareBound(db, sql, []Param{ParamInteger{now}})
	if err != nil {
		return NetCacheStats{}, err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	v, err := nextRow(db, stmt)
	if err != nil {
		return NetCacheStats{}, err
	}
	if !v {
		return NetCacheStats{}, DbError{Message: "Query returned no rows"}
	}
	total := int(SqliteNumber(stmt, 0))
	active := int(SqliteNumber(stmt, 1))
	hits := SqliteNumber(stmt, 2)
	if hits < 0 {
		return NetCacheStats{}, DbError{Message: "Integer " + strconv.FormatInt(hits, 10) + " out of range at index 2"}
	}
	sources, err := prepare(db, "SELECT source,COUNT(*) FROM research_cache GROUP BY source ORDER BY source")
	if err != nil {
		return NetCacheStats{}, err
	}
	defer func() {
		SqliteFinalize(sources)
	}()
	var counts rt.Map[string, int]
	for {
		v2, err := nextRow(db, sources)
		if err != nil {
			return NetCacheStats{}, err
		}
		if !v2 {
			break
		}
		counts.Insert(columnText(sources, 0), int(SqliteNumber(sources, 1)))
	}
	return NetCacheStats{
		TotalEntries:   total,
		ActiveEntries:  active,
		ExpiredEntries: total - active,
		TotalHits:      int(hits),
		BySource:       counts,
		Path:           path,
	}, nil
}

func netCacheOutput(h *Host, args []string) (string, error) {
	opts, err := netFlags(args, []string{"cache-dir"}, []string{"prune", "clear", "json"})
	if err != nil {
		return "", err
	}
	if opts.Has("help") {
		return "Usage: dmb-net cache-stats [--cache-dir PATH] [--prune] [--clear] [--json]\n", nil
	}
	var dir *string
	if opts.Has("cache-dir") {
		dir = new(optionValue(opts, "cache-dir"))
	} else {
		dir = nil
	}
	path := netCachePath(h, dir)
	db, err := netCacheOpen(h, path)
	if err != nil {
		return "", err
	}
	defer func() {
		SqliteClose(db)
	}()
	if optionValue(opts, "clear") == "true" {
		if _, err := netCacheClear(db); err != nil {
			return "", err
		}
	}
	if optionValue(opts, "prune") == "true" {
		if _, err := netCachePrune(db, netCacheNow(h)); err != nil {
			return "", err
		}
	}
	stats, err := netCacheStats(db, path, netCacheNow(h))
	if err != nil {
		return "", err
	}
	if optionValue(opts, "json") == "true" {
		return prettyJSON(jsonx.Encode(stats)) + "\n", nil
	}
	return "Cache: " + path + "\nEntries: " + strconv.Itoa(stats.ActiveEntries) + " active, " + strconv.Itoa(stats.ExpiredEntries) + " expired; hits: " + strconv.Itoa(stats.TotalHits) + "\n", nil
}

func netCacheCLI(h *Host, args []string) (byte, error) {
	output, err := netCacheOutput(h, args)
	if err != nil {
		switch failure := err.(type) {
		case UsageError:
			h.Stdio.Eprintln("dmb-net cache-stats: " + failure.Message)
			return 1, nil
		case DbError:
			h.Stdio.Eprintln("dmb-net cache-stats: " + failure.Message)
			return 1, nil
		default:
			panic("unreachable")
		}
	}
	if err := h.Stdio.Write([]byte(output)); err != nil {
		return 0, err
	}
	return 0, nil
}
