package dmb

import (
	"encoding/hex"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const cqMaxBytes int = 2097152

const cqCacheRel string = ".scratch/code-quality/ast-cache-v1.json"

func cqExt(path string) string {
	dot, ok := rt.FindLast(path, ".")
	if !ok {
		return ""
	}
	if dot == 0 || path[dot-1] == 47 || path[dot-1] == 92 {
		return ""
	}
	suffix := path[dot:len(path)]
	if strings.Contains(suffix, "/") || strings.Contains(suffix, "\\") {
		return ""
	}
	return rt.AsciiLower(suffix)
}

func cqAnalyzable(rel string, size int) bool {
	if size > cqMaxBytes {
		return false
	}
	ext := cqExt(rel)
	if ext == ".py" || ext == ".pyw" {
		return true
	}
	return cqBraceExt(ext) && !cqArtifact(rel)
}

func cqAnalyze(rel, text string) []CqFunction {
	ext := cqExt(rel)
	if ext == ".py" || ext == ".pyw" {
		return cqPython(rel, text)
	}
	if cqBraceExt(ext) {
		return cqBrace(rel, text, ext)
	}
	return []CqFunction{}
}

func cqQueueDirectory(h *Host, path string, stack *[]string) {
	v, _ := h.Fs.List(path)
	for _, entry := range v {
		if entry.Kind == sys.KindDir && cqSkip(entry.Name) {
			continue
		}
		if entry.Kind == sys.KindFile || entry.Kind == sys.KindDir {
			*stack = append(*stack, nativeJoin(path, entry.Name))
		}
	}
}

func cqSources(h *Host, root string, paths []string) []string {
	var stack []string
	if len(paths) == 0 {
		stack = append(stack, root)
	}
	for _, path := range paths {
		stack = append(stack, nativeJoin(root, path))
	}
	var visited rt.Set[string]
	var files []string
	for !(len(stack) == 0) {
		path2, ok := rt.Pop(&stack)
		if !ok {
			break
		}
		meta, err := h.Fs.Lstat(path2)
		if err != nil {
			continue
		}
		if meta.Kind == sys.KindSymlink {
			continue
		}
		key := rt.Replace(rt.Replace(path2, "\\", "/"), "/", "\x00")
		if !visited.Insert(key) {
			continue
		}
		if meta.Kind == sys.KindFile {
			if cqAnalyzable(path2, meta.Len) {
				files = append(files, key)
			}
		} else if meta.Kind == sys.KindDir {
			cqQueueDirectory(h, path2, &stack)
		}
	}
	// Rust PathBuf compares components, so a/b sorts before a.ts.
	rt.Sort(files)
	var result []string
	for _, key := range files {
		result = append(result, rt.Replace(key, "\x00", "/"))
	}
	return result
}

func cqReadSource(h *Host, path string) *string {
	fd, err := h.Fs.Open(path, sys.OpenRead)
	if err != nil {
		return nil
	}
	defer func() {
		_ = h.Fs.Close(fd)
	}()
	opened, err := h.Fs.StatFd(fd)
	if err != nil {
		return nil
	}
	if opened.Kind != sys.KindFile || opened.Len > cqMaxBytes {
		return nil
	}
	bytesValue := []byte(nil)
	for len(bytesValue) <= cqMaxBytes {
		n, err := h.Fs.ReadSomeMax(fd, &bytesValue, cqMaxBytes+1-len(bytesValue))
		if err != nil {
			return nil
		}
		if n == 0 {
			return new(rt.Lossy(bytesValue))
		}
	}
	return nil
}

type CqCached struct {
	Sha256    string         `json:"sha256,required"`
	IsTest    bool           `json:"is_test,required"`
	Sloc      int            `json:"sloc,required"`
	Summary   *CqFileSummary `json:"summary"`
	Functions *[]CqFunction  `json:"functions"`
}

func cqCacheSafe(h *Host, root string) bool {
	scratch, err := h.Fs.Lstat(nativeJoin(root, ".scratch"))
	if err != nil {
		return false
	}
	if scratch.Kind != sys.KindDir {
		return false
	}
	for _, rel := range []string{".scratch/code-quality", cqCacheRel} {
		info, err := h.Fs.Lstat(nativeJoin(root, rel))
		if err != nil {
			if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.NotFound {
				continue
			}
			if _, ok := err.(sys.IoError); ok {
				return false
			}
		}
		if rel == cqCacheRel {
			if info.Kind != sys.KindFile {
				return false
			}
		} else if info.Kind != sys.KindDir {
			return false
		}
	}
	return true
}

func cqCacheEnabled(h *Host, root string, paths []string) bool {
	if !(len(paths) == 0) || rt.Or(h.Env.Var("DMB_NO_AST_CACHE"), "") == "1" {
		return false
	}
	ok := !cqCacheSafe(h, root)
	if !ok {
		v, _ := h.Fs.Exists(nativeJoin(root, ".git"))
		ok = !v
	}
	if ok {
		return false
	}
	return boardGit(h, root, []string{"check-ignore", "-q", "--", cqCacheRel}) != nil
}

// Bump the analyzer revision when changing the Blood metric algorithms.
func cqCachePrefix() string {
	return `{"schema":"deepmodebot.ast-cache.v1:` + dmbVersion + `:blood-1","checksum":"`
}

func cqEncodeCache(rows rt.Map[string, CqCached]) string {
	entries := jsonx.Encode(rows)
	checksum := hex.EncodeToString(rt.SHA256([]byte(entries)))
	return cqCachePrefix() + checksum + `","entries":` + entries + "}"
}

func cqDecodeCache(payload string) rt.Map[string, CqCached] {
	prefixValue := cqCachePrefix()
	sep := `","entries":`
	start := len(prefixValue) + 64 + len(sep)
	if len(payload) < start+3 || !strings.HasPrefix(payload, prefixValue) || !strings.HasSuffix(payload, "}") {
		return rt.Map[string, CqCached]{}
	}
	// Validate bytes before slicing the UTF-8 text at fixed ASCII offsets.
	for i := len(prefixValue); i < start; i++ {
		if payload[i] >= 128 {
			return rt.Map[string, CqCached]{}
		}
	}
	if payload[len(prefixValue)+64:start] != sep {
		return rt.Map[string, CqCached]{}
	}
	entries := payload[start : len(payload)-1]
	if hex.EncodeToString(rt.SHA256([]byte(entries))) != payload[len(prefixValue):len(prefixValue)+64] {
		return rt.Map[string, CqCached]{}
	}
	v, _ := jsonx.Decode[rt.Map[string, CqCached]](entries)
	return v
}

type CqOutcome struct {
	Rel     string
	Entry   CqCached
	Changed bool
}

func cqScanOne(h *Host, root, path string, includeTests, cache bool, prior rt.Map[string, CqCached]) *CqOutcome {
	rel := rt.Or(fenceRelative(root, path), path)
	testFile := cqTestPath(rel)
	full := !testFile || includeTests
	found := cqReadSource(h, path)
	if found == nil {
		return nil
	}
	var digest string
	if cache {
		digest = hex.EncodeToString(rt.SHA256([]byte(*found)))
	} else {
		digest = ""
	}
	if cache {
		if found2 := prior.Lookup(rel); found2 != nil && found2.Sha256 == digest && found2.IsTest == testFile && (!full || found2.Summary != nil && found2.Functions != nil) {
			return new(CqOutcome{Rel: rel, Entry: rt.Clone(*found2), Changed: false})
		}
	}
	lines := rt.Lines(*found)
	entry := CqCached{Sha256: digest, IsTest: testFile, Sloc: cqLines(lines, 1, len(lines), cqExt(rel))}
	if full {
		functions := cqAnalyze(rel, *found)
		entry.Summary = new(cqFileSummary(rel, testFile, entry.Sloc, functions))
		entry.Functions = new(functions)
	}
	return new(CqOutcome{Rel: rel, Entry: entry, Changed: true})
}

func cqUpdateCache(h *Host, root string, outcomes []*CqOutcome, previous int) {
	count := 0
	changed := false
	for _, result := range outcomes {
		if result != nil {
			count++
			if result.Changed {
				changed = true
			}
		}
	}
	if !changed && count == previous || !cqCacheSafe(h, root) {
		return
	}
	var rows rt.Map[string, CqCached]
	for _, result2 := range outcomes {
		if result2 != nil {
			rows.Insert(result2.Rel, rt.Clone(result2.Entry))
		}
	}
	if err := h.Fs.MakeDirAll(nativeJoin(root, ".scratch/code-quality")); err != nil {
		return
	}
	_ = boardAtomic(h, root, nativeJoin(root, cqCacheRel), cqEncodeCache(rows))
}

func cqScan(h *Host, root string, paths []string, includeTests bool) CqScanReport {
	v, err := realPath(h, root)
	if err != nil {
		v = root
	}
	resolved := rt.Replace(v, "\\", "/")
	files := cqSources(h, resolved, paths)
	cache := cqCacheEnabled(h, resolved, paths)
	var prior rt.Map[string, CqCached]
	if cache {
		v2, _ := h.Fs.ReadText(nativeJoin(resolved, cqCacheRel))
		prior = cqDecodeCache(v2)
	} else {
		prior = rt.Map[string, CqCached]{}
	}
	results := rt.ParMap(h.Tasks, files, func(path string) *CqOutcome { return cqScanOne(h, resolved, path, includeTests, cache, prior) })
	if cache {
		cqUpdateCache(h, resolved, results, prior.Len())
	}
	testFiles := 0
	testLines := 0
	var summaries []CqFileSummary
	var functions []CqFunction
	for _, result := range results {
		if result == nil {
			continue
		}
		if result.Entry.IsTest && !includeTests {
			testFiles++
			testLines += result.Entry.Sloc
		} else {
			if result.Entry.Summary == nil {
				continue
			}
			if result.Entry.Functions == nil {
				continue
			}
			summaries = append(summaries, *result.Entry.Summary)
			for _, f := range *result.Entry.Functions {
				functions = append(functions, f)
			}
		}
	}
	report := cqSummary(resolved, summaries, functions)
	report.Overview.TestFiles = testFiles
	report.Overview.TestLines = testLines
	return report
}
