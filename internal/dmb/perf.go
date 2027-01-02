package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

var perfExts []string = []string{"py", "go", "rs", "cs", "fs", "ts", "tsx", "js", "jsx", "mjs", "java", "kt", "c", "cc", "cxx", "cpp", "h", "hpp", "zig", "sql"}

func perfMatches(value string, patterns []string) bool {
	for _, item := range patterns {
		if strings.Contains(value, item) {
			return true
		}
	}
	return false
}

func perfTestPath(rel string) bool {
	low := rt.AsciiLower(rel)
	return strings.HasPrefix(low, "test_") || perfMatches(low, []string{"/tests/", "/test/", "/test_", "_test.", ".test.", ".spec."})
}

func perfRuntime(rel string, ext, trim string, ln int, named bool, out *[]SlopFinding) {
	if ext == "go" && rel != "internal/dmb/perf.go" && (strings.Contains(trim, "gin-contrib/gzip") || strings.Contains(trim, "gzip.Gzip(")) {
		*out = append(*out, SlopFinding{
			Rule:     "PERF-GO-001",
			Severity: "high",
			File:     rel,
			Line:     ln,
			Message:  "gin-contrib/gzip allocates ~1 MB flate writer before DB wait; prefer gzhttp.",
			Fix:      "",
		})
	}
	if ext == "py" && strings.Contains(trim, "statement_cache_size=0") && !named {
		*out = append(*out, SlopFinding{
			Rule:     "PERF-PY-001",
			Severity: "high",
			File:     rel,
			Line:     ln,
			Message:  "asyncpg statement_cache_size=0 forces re-planning unless named prepared statements are used.",
			Fix:      "",
		})
	}
	if (ext == "cs" || ext == "fs") && strings.Contains(trim, "new GZipStream(") && !strings.Contains(trim, "leaveOpen") {
		*out = append(*out, SlopFinding{
			Rule:     "PERF-NET-001",
			Severity: "high",
			File:     rel,
			Line:     ln,
			Message:  "GZipStream without leaveOpen: true closes backing MemoryStream.",
			Fix:      "",
		})
	}
}

func perfSQL(rel, low string, ln int, pattern bool, out *[]SlopFinding) {
	if !pattern && strings.Contains(low, "pragma") && strings.Contains(low, "mmap_size") && !perfMatches(low, []string{"mmap_size = 0", "mmap_size=0", "mmap_size={"}) {
		*out = append(*out, SlopFinding{
			Rule:     "PERF-SQLITE-001",
			Severity: "high",
			File:     rel,
			Line:     ln,
			Message:  "SQLite mmap_size > 0 adds WAL-index probe overhead; prefer mmap_size=0.",
			Fix:      "",
		})
	}
	if !pattern && strings.Contains(low, "pragma") && strings.Contains(low, "synchronous") && strings.Contains(low, "full") {
		*out = append(*out, SlopFinding{
			Rule:     "PERF-SQLITE-002",
			Severity: "medium",
			File:     rel,
			Line:     ln,
			Message:  "SQLite synchronous=FULL fsyncs every commit; use synchronous=NORMAL in WAL mode.",
			Fix:      "",
		})
	}
	if !pattern && strings.Contains(low, "select ") && strings.Contains(low, " limit ") && strings.Contains(low, " offset ") {
		*out = append(*out, SlopFinding{
			Rule:     "PERF-DB-002",
			Severity: "medium",
			File:     rel,
			Line:     ln,
			Message:  "SQL OFFSET pagination scans O(N) skipped rows; prefer keyset pagination.",
			Fix:      "",
		})
	}
}

func perfPython(rel string, raw, trim string, ln int, pattern bool, asyncPy *bool, asyncIndent *int, loopIndent **int, out *[]SlopFinding) {
	indent, _ := rt.Find(raw, trim)
	if strings.HasPrefix(trim, "async def ") {
		*asyncPy = true
		*asyncIndent = indent
	} else if (strings.HasPrefix(trim, "def ") || strings.HasPrefix(trim, "class ")) && indent <= *asyncIndent {
		*asyncPy = false
	}
	if strings.HasPrefix(trim, "for ") || strings.HasPrefix(trim, "async for ") || strings.HasPrefix(trim, "while ") {
		*loopIndent = new(indent)
	} else if found := *loopIndent; found != nil && indent <= *found {
		*loopIndent = nil
	}
	if *asyncPy && perfMatches(trim, []string{"time.sleep(", "subprocess.run(", "requests.get(", "requests.post("}) {
		*out = append(*out, SlopFinding{
			Rule:     "PERF-ASYNC-001",
			Severity: "high",
			File:     rel,
			Line:     ln,
			Message:  "Blocking sync call inside `async def` stalls the event loop.",
			Fix:      "",
		})
	}
	found2 := *loopIndent
	if found2 == nil {
		return
	}
	if indent <= *found2 || pattern {
		return
	}
	if !strings.Contains(trim, "executemany(") && perfMatches(trim, []string{".execute(", ".fetch(", ".fetchrow(", ".fetchval(", ".find_one(", ".find_unique(", ".scalar(", ".scalars("}) {
		*out = append(*out, SlopFinding{
			Rule:     "PERF-DB-001",
			Severity: "high",
			File:     rel,
			Line:     ln,
			Message:  "Database/ORM query inside a loop triggers N+1 round trips; batch with `ANY($1)` or `IN (...)`.",
			Fix:      "",
		})
	} else if strings.Contains(trim, "await ") && !perfMatches(trim, []string{".sleep(", ".wait_closed(", ".drain(", ".aclose(", ".close("}) {
		*out = append(*out, SlopFinding{
			Rule:     "PERF-ASYNC-002",
			Severity: "high",
			File:     rel,
			Line:     ln,
			Message:  "Serial `await` inside loop causes N+1 latency waterfall; batch IDs or bound concurrency.",
			Fix:      "",
		})
	}
}

func perfScan(rel string, text, ext string) []SlopFinding {
	var out []SlopFinding
	if slices.Contains(slopJsExts, ext) && ext != "cjs" {
		out = perfJs(rel, text, ext)
	} else {
		out = []SlopFinding{}
	}
	asyncPy := false
	asyncIndent := 0
	var loopIndent *int
	named := strings.Contains(text, "name=")
	cpp := []string{"cpp", "cc", "cxx", "hpp", "h"}
	ln := 0
	for _, raw := range rt.Lines(text) {
		ln++
		trim := rt.Trim(raw)
		if trim == "" || strings.HasPrefix(trim, "#") || strings.HasPrefix(trim, "//") || strings.HasPrefix(trim, "*") {
			continue
		}
		low := rt.AsciiLower(trim)
		perfRuntime(rel, ext, trim, ln, named, &out)
		pattern := strings.Contains(trim, "re.compile(") || strings.Contains(trim, "low.contains(")
		perfSQL(rel, low, ln, pattern, &out)
		if slices.Contains(cpp, ext) && strings.Contains(trim, "std::unordered_map<") {
			out = append(out, SlopFinding{
				Rule:     "PERF-CPP-001",
				Severity: "medium",
				File:     rel,
				Line:     ln,
				Message:  "std::unordered_map allocates per-node heap entries; prefer flat hash maps.",
				Fix:      "",
			})
		}
		if ext != "py" {
			continue
		}
		perfPython(rel, raw, trim, ln, pattern, &asyncPy, &asyncIndent, &loopIndent, &out)
	}
	return out
}

type PerfRow struct {
	RuleID   string `json:"rule_id,required"`
	Severity string `json:"severity,required"`
	File     string `json:"file,required"`
	Line     int    `json:"line,required"`
	Message  string `json:"message,required"`
}

func perfFile(h *Host, root, rel string) []SlopFinding {
	bytesValue, err := h.Fs.Read(nativeJoin(root, rel))
	if err != nil {
		return []SlopFinding{}
	}
	text, err := rt.Text(bytesValue)
	if err != nil {
		return []SlopFinding{}
	}
	v, _ := rt.Extension(rel)
	return perfScan(rel, text, rt.AsciiLower(v))
}

func perfPaths(h *Host, root string, files, args []string) []string {
	var paths []string
	if len(files) == 0 {
		for _, rel := range gateWalkFiles(h, root, perfExts) {
			if slices.Contains(args, "--include-tests") || !perfTestPath(rel) {
				paths = append(paths, rel)
			}
		}
	} else {
		for _, file := range files {
			path, err := realPath(h, nativeJoin(root, file))
			if err != nil {
				continue
			}
			meta, err := h.Fs.Stat(path)
			if err != nil {
				continue
			}
			if meta.Kind == sys.KindFile {
				found := fenceRelative(root, path)
				if found == nil {
					found = new(rt.Replace(path, "\\", "/"))
				}
				paths = append(paths, *found)
			}
		}
	}
	rt.Sort(paths)
	return paths
}

func perfCLI(h *Host, args []string) (byte, error) {
	usage := "[--root DIR] [--files PATH...] [--fail-on-high] [--include-tests] [--json]"
	v, err := gateUsage(h, "perf", args, usage, []string{"--include-tests", "--fail-on-high", "--json"}, []string{"--root", "--files"})
	if err != nil {
		return 0, err
	}
	if v != nil {
		return *v, nil
	}
	opts, err := gateScanArgs(args, false)
	if err != nil {
		return 2, nil
	}
	root, err := realPath(h, opts.Root)
	if err != nil {
		return 0, err
	}
	paths := perfPaths(h, root, opts.Files, args)
	groups := rt.ParMap(h.Tasks, paths, func(rel string) []SlopFinding { return perfFile(h, root, rel) })
	var rows []PerfRow
	high := false
	for _, group := range groups {
		for _, f := range group {
			if f.Severity == "high" {
				high = true
			}
			rows = append(rows, PerfRow{RuleID: f.Rule, Severity: f.Severity, File: f.File, Line: f.Line, Message: f.Message})
		}
	}
	slices.SortStableFunc(rows, func(a PerfRow, b PerfRow) int {
		if a.File < b.File {
			return -1
		}
		if a.File > b.File {
			return 1
		}
		if a.Line < b.Line {
			return -1
		}
		if a.Line > b.Line {
			return 1
		}
		return 0
	})
	if opts.JSON {
		if err := h.Stdio.Write([]byte(`{"engine":"rust-parallel","files":` + strconv.Itoa(len(paths)) + ",\"findings\":" + jsonx.Encode(rows) + "}\n")); err != nil {
			return 0, err
		}
	} else {
		if err := h.Stdio.Write([]byte("dmb-gate perf: scanned " + strconv.Itoa(len(paths)) + " files, " + strconv.Itoa(len(rows)) + " findings\n")); err != nil {
			return 0, err
		}
		for _, f := range rows {
			if err := h.Stdio.Write([]byte("  [" + rt.AsciiUpper(f.Severity) + "] " + f.RuleID + " " + f.File + ":" + strconv.Itoa(f.Line) + " - " + f.Message + "\n")); err != nil {
				return 0, err
			}
		}
	}
	if high && slices.Contains(args, "--fail-on-high") {
		return 1, nil
	}
	return 0, nil
}
