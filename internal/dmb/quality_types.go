package dmb

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type CqTokens struct {
	Tokens []string
	Lines  []int
	Closes rt.Map[int, int]
}

type CqMeasure struct {
	Cognitive      int
	Cyclomatic     int
	Nesting        int
	Npath          int
	Exits          int
	FanOut         int
	TrivialWrapper bool
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *CqMeasure) SetDefaults() {
	v.Cyclomatic = 1
	v.Npath = 1
}

type CqFunction struct {
	Name           string  `json:"name,required"`
	File           string  `json:"file,required"`
	Line           int     `json:"line,required"`
	EndLine        int     `json:"end_line,required"`
	Cognitive      int     `json:"cognitive,required"`
	Cyclomatic     int     `json:"cyclomatic,required"`
	Nesting        int     `json:"nesting,required"`
	Npath          int     `json:"npath,required"`
	NpathStr       *string `json:"npath_str,omitempty"`
	Exits          int     `json:"exits,required"`
	Lines          int     `json:"lines,required"`
	Params         int     `json:"params,required"`
	FanOut         int     `json:"fan_out,required"`
	TrivialWrapper bool    `json:"trivial_wrapper,required"`
}

const cqCap int = 1000000000000000000

func cqAdd(a, b int) int {
	if b >= cqCap || a >= cqCap-b {
		return cqCap
	}
	return a + b
}

func cqMul(a, b int) int {
	if b != 0 && a > cqCap/b {
		return cqCap
	}
	return a * b
}

func cqFunction(rel, name string, line, end int, params, sloc int, m CqMeasure) CqFunction {
	paths := max(1, min(m.Npath, cqCap))
	var v *string
	if paths > 9007199254740991 {
		v = new(strconv.Itoa(paths))
	} else {
		v = nil
	}
	return CqFunction{
		Name:           name,
		File:           rel,
		Line:           line,
		EndLine:        end,
		Cognitive:      m.Cognitive,
		Cyclomatic:     m.Cyclomatic,
		Nesting:        m.Nesting,
		Npath:          paths,
		NpathStr:       v,
		Exits:          max(1, m.Exits),
		Lines:          max(1, sloc),
		Params:         params,
		FanOut:         m.FanOut,
		TrivialWrapper: m.TrivialWrapper,
	}
}

func cqMetric(f CqFunction, key string) int {
	switch key {
	case "cognitive":
		return f.Cognitive
	case "cyclomatic":
		return f.Cyclomatic
	case "nesting":
		return f.Nesting
	case "npath":
		return f.Npath
	case "exits":
		return f.Exits
	case "lines":
		return f.Lines
	case "params":
		return f.Params
	case "fan_out":
		return f.FanOut
	default:
		return 0
	}
}

func cqIdent(s string) bool {
	if s == "" || s[0] >= 48 && s[0] <= 57 {
		return false
	}
	for _, c := range []byte(s) {
		if !rt.IsASCIIAlnum(c) && c != 95 && c != 36 {
			return false
		}
	}
	return true
}

func cqJs(s string) bool {
	switch s {
	case ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs":
		return true
	default:
		return false
	}
}

func cqControl(s string) bool {
	switch s {
	case "if", "else", "for", "while", "do", "loop", "switch", "match", "catch", "try", "finally", "with", "synchronized", "unsafe", "defer", "return", "throw", "new", "delete", "typeof", "sizeof", "await", "yield", "case", "default", "select", "go", "else if", "class", "struct", "enum", "trait", "impl", "interface", "namespace", "module", "package", "import", "export", "type", "typedef", "using", "macro_rules":
		return true
	default:
		return false
	}
}

func cqIntro(s string) bool {
	switch s {
	case "function", "fn", "func", "fun", "def":
		return true
	default:
		return false
	}
}

func cqModifier(s string) bool {
	switch s {
	case "pub", "public", "private", "protected", "internal", "static", "async", "export", "default", "const", "constexpr", "inline", "virtual", "override", "final", "abstract", "extern", "unsafe", "mut", "readonly", "sealed", "open", "suspend", "operator", "infix", "tailrec":
		return true
	default:
		return false
	}
}

func cqBuiltin(s string) bool {
	switch s {
	case "abs", "aiter", "all", "anext", "any", "ascii", "bin", "bool", "breakpoint", "bytearray", "bytes", "callable", "chr", "classmethod", "compile", "complex", "delattr", "dict", "dir", "divmod", "enumerate", "eval", "exec", "filter", "float", "format", "frozenset", "getattr", "globals", "hasattr", "hash", "help", "hex", "id", "input", "int", "isinstance", "issubclass", "iter", "len", "list", "locals", "map", "max", "memoryview", "min", "next", "object", "oct", "open", "ord", "pow", "print", "property", "range", "repr", "reversed", "round", "set", "setattr", "slice", "sorted", "staticmethod", "str", "sum", "super", "tuple", "type", "vars", "zip", "__import__", "ArithmeticError", "AssertionError", "AttributeError", "BaseException", "BaseExceptionGroup", "BlockingIOError", "BrokenPipeError", "BufferError", "BytesWarning", "ChildProcessError", "ConnectionAbortedError", "ConnectionError", "ConnectionRefusedError", "ConnectionResetError", "DeprecationWarning", "EOFError", "EncodingWarning", "EnvironmentError", "Exception", "ExceptionGroup", "FileExistsError", "FileNotFoundError", "FloatingPointError", "FutureWarning", "GeneratorExit", "IOError", "ImportError", "ImportWarning", "IndentationError", "IndexError", "InterruptedError", "IsADirectoryError", "KeyError", "KeyboardInterrupt", "LookupError", "MemoryError", "ModuleNotFoundError", "NameError", "NotADirectoryError", "NotImplementedError", "OSError", "OverflowError", "PendingDeprecationWarning", "PermissionError", "ProcessLookupError", "RecursionError", "ReferenceError", "ResourceWarning", "RuntimeError", "RuntimeWarning", "StopAsyncIteration", "StopIteration", "SyntaxError", "SyntaxWarning", "SystemError", "SystemExit", "TabError", "TimeoutError", "TypeError", "UnboundLocalError", "UnicodeDecodeError", "UnicodeEncodeError", "UnicodeError", "UnicodeTranslateError", "UnicodeWarning", "UserWarning", "ValueError", "Warning", "WindowsError", "ZeroDivisionError", "String", "Number", "Boolean", "BigInt", "Symbol", "Array", "Object", "JSON", "Math", "Date", "RegExp", "Error", "Promise", "Map", "Set", "parseInt", "parseFloat", "encodeURIComponent", "decodeURIComponent", "Ok", "Err", "Some", "Box", "Arc", "Rc", "Vec", "Path", "PathBuf":
		return true
	default:
		return false
	}
}

func cqPyNoncall(s string) bool {
	switch s {
	case "if", "elif", "else", "for", "while", "return", "yield", "raise", "assert", "del", "and", "or", "not", "in", "is", "lambda", "with", "except", "finally", "try", "class", "def", "async", "await", "import", "from", "as", "global", "nonlocal", "pass", "break", "continue":
		return true
	default:
		return false
	}
}

func cqSkip(s string) bool {
	switch s {
	case ".git", ".hg", ".svn", ".scratch", ".worktrees", ".venv", "venv", "node_modules", "dist", "build", "target", "out", ".next", ".nuxt", "__pycache__", ".mypy_cache", ".pytest_cache", ".ruff_cache", "vendor", "third_party", ".deepmodebot", "coverage":
		return true
	default:
		return false
	}
}

func cqBraceExt(s string) bool {
	switch s {
	case ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs", ".rs", ".blood", ".go", ".java", ".c", ".cc", ".cpp", ".cxx", ".h", ".hpp", ".cs", ".baml", ".swift", ".kt", ".kts", ".zig":
		return true
	default:
		return false
	}
}

func cqBlockHasCode(s string, block *bool) bool {
	var offset int
	if *block {
		offset = 0
	} else {
		offset = 2
	}
	parts := rt.SplitN(s[offset:len(s)], "*/", 2)
	*block = len(parts) == 1
	if !*block {
		tail := rt.Trim(parts[1])
		if tail != "" && !strings.HasPrefix(tail, "//") {
			return true
		}
	}
	return false
}

func cqLines(lines []string, start, end int, ext string) int {
	var lo int
	if start == 0 {
		lo = 0
	} else {
		lo = start - 1
	}
	hi := min(end, len(lines))
	if lo >= hi {
		return 0
	}
	block := false
	count := 0
	for i := lo; i < hi; i++ {
		s := rt.Trim(lines[i])
		if s == "" {
			continue
		}
		if ext == ".py" || ext == ".pyw" {
			if !strings.HasPrefix(s, "#") {
				count++
			}
			continue
		}
		if block || strings.HasPrefix(s, "/*") {
			if cqBlockHasCode(s, &block) {
				count++
			}
		} else if !strings.HasPrefix(s, "//") {
			count++
		}
	}
	return count
}

type CqFileSummary struct {
	File            string `json:"file,required"`
	IsTest          bool   `json:"is_test,required"`
	Lines           int    `json:"lines,required"`
	Functions       int    `json:"functions,required"`
	CognitiveTotal  int    `json:"cognitive_total,required"`
	CognitiveMax    int    `json:"cognitive_max,required"`
	CyclomaticTotal int    `json:"cyclomatic_total,required"`
	CyclomaticMax   int    `json:"cyclomatic_max,required"`
	NestingMax      int    `json:"nesting_max,required"`
	NpathMax        int    `json:"npath_max,required"`
	ExitsTotal      int    `json:"exits_total,required"`
	TrivialWrappers int    `json:"trivial_wrappers,required"`
}

type CqErosionMetrics struct {
	MassCc                 float64  `json:"mass_cc,required"`
	HighCcMassPct          float64  `json:"high_cc_mass_pct,required"`
	Top20CognitiveSharePct float64  `json:"top20_cognitive_share_pct,required"`
	TrivialWrappersCount   int      `json:"trivial_wrappers_count,required"`
	TrivialWrappers        []string `json:"trivial_wrappers,required"`
	TinyFunctionsPct       float64  `json:"tiny_functions_pct,required"`
}

type CqWorstLocation struct {
	Name string `json:"name,required"`
	File string `json:"file,required"`
	Line int    `json:"line,required"`
}

type CqMetricSummary struct {
	Total *int             `json:"total"`
	Avg   float64          `json:"avg,required"`
	Max   int              `json:"max,required"`
	Worst *CqWorstLocation `json:"worst"`
}

type CqOverviewSummary struct {
	Functions int `json:"functions,required"`
	Files     int `json:"files,required"`
	Lines     int `json:"lines,required"`
	TestFiles int `json:"test_files,required"`
	TestLines int `json:"test_lines,required"`
}

type CqScanReport struct {
	Root       string                          `json:"root,required"`
	Overview   CqOverviewSummary               `json:"overview,required"`
	Complexity rt.Map[string, CqMetricSummary] `json:"complexity,required"`
	Erosion    CqErosionMetrics                `json:"erosion,required"`
	Files      []CqFileSummary                 `json:"files,required"`
	Functions  []CqFunction                    `json:"functions,required"`
}

type CqDiffMetricValues struct {
	Cognitive  int `json:"cognitive,required"`
	Cyclomatic int `json:"cyclomatic,required"`
	Nesting    int `json:"nesting,required"`
	Npath      int `json:"npath,required"`
	Exits      int `json:"exits,required"`
}

type CqMetricChange struct {
	Metric      string `json:"metric,required"`
	Before      int    `json:"before,required"`
	After       int    `json:"after,required"`
	Significant bool   `json:"significant,required"`
}

type CqFunctionChange struct {
	Key         string             `json:"key,required"`
	Name        string             `json:"name,required"`
	File        string             `json:"file,required"`
	Line        int                `json:"line,required"`
	Worse       bool               `json:"worse,required"`
	Significant bool               `json:"significant,required"`
	Blocking    bool               `json:"blocking,required"`
	Metrics     CqDiffMetricValues `json:"metrics,required"`
	Changes     []CqMetricChange   `json:"changes,required"`
}

type CqDiffReport struct {
	Root               string             `json:"root,required"`
	Base               *string            `json:"base"`
	FilesCompared      []string           `json:"files_compared,required"`
	Headline           string             `json:"headline,required"`
	BaseLines          int                `json:"base_lines,required"`
	HeadLines          int                `json:"head_lines,required"`
	HasFunctionDelta   bool               `json:"has_function_delta,required"`
	Worse              []CqFunctionChange `json:"worse,required"`
	SignificantWorse   []CqFunctionChange `json:"significant_worse,required"`
	BlockingWorse      []CqFunctionChange `json:"blocking_worse,required"`
	Better             []CqFunctionChange `json:"better,required"`
	SignificantBetter  []CqFunctionChange `json:"significant_better,required"`
	Added              []CqFunction       `json:"added,required"`
	AddedOutliers      []CqFunction       `json:"added_outliers,required"`
	BlockingOutliers   []CqFunction       `json:"blocking_outliers,required"`
	NewTrivialWrappers []CqFunction       `json:"new_trivial_wrappers,required"`
	Removed            []string           `json:"removed,required"`
	ErosionBefore      CqErosionMetrics   `json:"erosion_before,required"`
	ErosionAfter       CqErosionMetrics   `json:"erosion_after,required"`
}

type CqAckEntry struct {
	FnKey     string             `json:"fn_key,required"`
	File      string             `json:"file,required"`
	Name      string             `json:"name,required"`
	Line      int                `json:"line,required"`
	Metrics   CqDiffMetricValues `json:"metrics,required"`
	Reason    string             `json:"reason,required"`
	AckedUtc  string             `json:"acked_utc,required"`
	AckSha256 string             `json:"ack_sha256,required"`
}

type CqReceipt struct {
	Version                 uint32   `json:"version,required"`
	Mode                    string   `json:"mode,required"`
	Staged                  bool     `json:"staged,required"`
	Base                    string   `json:"base,required"`
	FilesCompared           []string `json:"files_compared,required"`
	CodeTreeSha             string   `json:"code_tree_sha,required"`
	HasFunctionDelta        bool     `json:"has_function_delta,required"`
	BlockingWorseCount      int      `json:"blocking_worse_count,required"`
	BlockingOutliersCount   int      `json:"blocking_outliers_count,required"`
	NewTrivialWrappersCount int      `json:"new_trivial_wrappers_count,required"`
	ObservedUtc             string   `json:"observed_utc,required"`
	ReceiptSha256           string   `json:"receipt_sha256,required"`
}

func cqDiffMetrics(f CqFunction) CqDiffMetricValues {
	return CqDiffMetricValues{Cognitive: f.Cognitive, Cyclomatic: f.Cyclomatic, Nesting: f.Nesting, Npath: f.Npath, Exits: f.Exits}
}
