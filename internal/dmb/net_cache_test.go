package dmb

import (
	"math"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_NetCache_ResearchCacheKeysUseSortedInstitutionsAndNormalizedASCIIQueries(t *testing.T) {
	key := netCacheKey("openalex", " A \t B ", 5, false, nil, []string{"b", "a"})
	if key != "553b28c60911eb3712c81646389b9d1fd62a3362ebf8db0e788099f780da3ba8" {
		t.Fatal("assert failed: key != \"553b28c60911eb3712c81646389b9d1fd62a3362ebf8db0e788099f780da3ba8\"")
	}
	if key != netCacheKey("openalex", "a b", 5, false, nil, []string{"a", "b"}) {
		t.Fatal("assert failed: key != netCacheKey(\"openalex\", \"a b\", 5, false, nil, []string{\"a\", \"b\"})")
	}
	if key == netCacheKey("openalex", "a b", 5, true, nil, []string{"a", "b"}) {
		t.Fatal("assert failed: key == netCacheKey(\"openalex\", \"a b\", 5, true, nil, []string{\"a\", \"b\"})")
	}
	if key == netCacheKey("openalex", "a b", 5, false, new(uint32(2024)), []string{"a", "b"}) {
		t.Fatal("assert failed: key == netCacheKey(\"openalex\", \"a b\", 5, false, new(uint32(2024)), []string{\"a\", \"b\"})")
	}
}

func Test_NetCache_ResearchCacheOverridesPreserveExplicitFilenamesAndExistingIgnoreRules(t *testing.T) {
	h := &Host{}
	h.Env = sys.NewEnv()
	h.Fs = sys.NewMemFs()
	h.Env.Set("DMB_RESEARCH_CACHE_DIR", "env.db")
	if netCachePath(h, nil) != "env.db" {
		t.Fatal("assert failed: netCachePath(h, nil) != \"env.db\"")
	}
	if netCachePath(h, new("Mixed.DB")) != "Mixed.DB" {
		t.Fatal("assert failed: netCachePath(h, new(\"Mixed.DB\")) != \"Mixed.DB\"")
	}
	if netCachePath(h, new("cache")) != nativeJoin("cache", "research-cache.db") {
		t.Fatal("assert failed: netCachePath(h, new(\"cache\")) != nativeJoin(\"cache\", \"research-cache.db\")")
	}
	netCacheIgnore(h, "/repo/.scratch")
	ignore := nativeJoin("/repo/.scratch", ".gitignore")
	v, err := h.Fs.ReadText(ignore)
	if err != nil {
		t.Fatal(err)
	}
	if v != "*\n" {
		t.Fatal("assert failed: v != \"*\\n\"")
	}
	if err := h.Fs.WriteText(ignore, "custom\n"); err != nil {
		t.Fatal(err)
	}
	netCacheIgnore(h, "/repo/.scratch")
	v2, err := h.Fs.ReadText(ignore)
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "custom\n" {
		t.Fatal("assert failed: v2 != \"custom\\n\"")
	}
}

func Test_NetCache_ResearchCacheCountsHitsAcrossUpdatesAndDistinguishesPruningFromClearing(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	db, err := netCacheOpen(h, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		SqliteClose(db)
	}()
	item := NetCacheEntry{Key: "one", Source: "openalex", Query: "a b", Payload: `[{"title":"study"}]`}
	school := NetCacheEntry{Key: "two", Source: "institution", Query: "MIT", Payload: `{"openalex_id":"I1"}`}
	if err := netCacheStore(db, item, 100, 10); err != nil {
		t.Fatal(err)
	}
	hit, err := netCacheLoad(db, "one", 109)
	if err != nil {
		t.Fatal(err)
	}
	v, err := jsonx.Parse(item.Payload)
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(hit, new(v)) {
		t.Fatal("assert failed: !rt.Equal(hit, new(v))")
	}
	if err := netCacheStore(db, item, 109, 10); err != nil {
		t.Fatal(err)
	}
	if err := netCacheStore(db, school, 110, netInstitutionTtl); err != nil {
		t.Fatal(err)
	}
	stats, err := netCacheStats(db, ":memory:", 119)
	if err != nil {
		t.Fatal(err)
	}
	if !(stats.TotalEntries == 2 && stats.TotalHits == 1) {
		t.Fatal("assert failed: !(stats.TotalEntries == 2 && stats.TotalHits == 1)")
	}
	if !(stats.ActiveEntries == 1 && stats.ExpiredEntries == 1) {
		t.Fatal("assert failed: !(stats.ActiveEntries == 1 && stats.ExpiredEntries == 1)")
	}
	v2, ok := stats.BySource.Get("openalex")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if v2 != 1 {
		t.Fatal("assert failed: v2 != 1")
	}
	v3, ok2 := stats.BySource.Get("institution")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if v3 != 1 {
		t.Fatal("assert failed: v3 != 1")
	}
	v4, err := netCachePrune(db, 119)
	if err != nil {
		t.Fatal(err)
	}
	if v4 != 1 {
		t.Fatal("assert failed: v4 != 1")
	}
	v5, err := netCacheLoad(db, "one", 119)
	if err != nil {
		t.Fatal(err)
	}
	if v5 != nil {
		t.Fatal("assert failed: v5 != nil")
	}
	v6, err := netCacheClear(db)
	if err != nil {
		t.Fatal(err)
	}
	if v6 != 1 {
		t.Fatal("assert failed: v6 != 1")
	}
	v7, err := netCacheStats(db, ":memory:", 119)
	if err != nil {
		t.Fatal(err)
	}
	if v7.TotalEntries != 0 {
		t.Fatal("assert failed: v7.TotalEntries != 0")
	}
	if err := netCacheStore(db, item, 119, 0); err != nil {
		t.Fatal(err)
	}
	v8, err := netCacheLoad(db, "one", 119)
	if err != nil {
		t.Fatal(err)
	}
	if v8 != nil {
		t.Fatal("assert failed: v8 != nil")
	}
	if err := netCacheStore(db, item, 120, math.MaxInt); err != nil {
		t.Fatal(err)
	}
	v9, err := scalar(db, "SELECT expires_at_epoch FROM research_cache")
	if err != nil {
		t.Fatal(err)
	}
	if v9 != int64(math.MaxInt64) {
		t.Fatal("assert failed: v9 != int64(math.MaxInt64)")
	}
	if err := execute(db, "UPDATE research_cache SET payload_json='malformed'"); err != nil {
		t.Fatal(err)
	}
	if rt.Try(netCacheLoad(db, "one", 120)).Err == nil {
		t.Fatal("assert failed: rt.Try(netCacheLoad(db, \"one\", 120)).Err == nil")
	}
	v10, err := netCacheStats(db, ":memory:", 120)
	if err != nil {
		t.Fatal(err)
	}
	if v10.TotalHits != 0 {
		t.Fatal("assert failed: v10.TotalHits != 0")
	}
}

func Test_NetCache_ResearchCacheHelpAndInvalidFlagsDoNotTouchTheDatabase(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	h.Clock = sys.FixedClock()
	h.Stdio = sys.CaptureStdio()
	v, err := netCacheCLI(h, []string{"--clear", "--help"})
	if err != nil {
		t.Fatal(err)
	}
	if v != 0 {
		t.Fatal("assert failed: v != 0")
	}
	v2, err := h.Stdio.StdoutText()
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "Usage: dmb-net cache-stats [--cache-dir PATH] [--prune] [--clear] [--json]\n" {
		t.Fatal("assert failed: v2 != \"Usage: dmb-net cache-stats [--cache-dir PATH] [--prune] [--clear] [--json]\\n\"")
	}
	v3, err := netCacheCLI(h, []string{"--cache-dir", "--prune"})
	if err != nil {
		t.Fatal(err)
	}
	if v3 != 1 {
		t.Fatal("assert failed: v3 != 1")
	}
	v4, err := h.Stdio.StderrText()
	if err != nil {
		t.Fatal(err)
	}
	if v4 != "dmb-net cache-stats: flag needs an argument: --cache-dir\n" {
		t.Fatal("assert failed: v4 != \"dmb-net cache-stats: flag needs an argument: --cache-dir\\n\"")
	}
}
