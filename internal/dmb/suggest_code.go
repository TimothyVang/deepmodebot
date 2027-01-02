package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type SuggestCode struct {
	Debt               []jsonx.Value
	UntestedDirs       []string
	CodeFileCount      int
	CoreModules        []rt.Tuple2[string, int]
	RepoSmells         []jsonx.Value
	SubsystemFanIn     rt.Map[string, int]
	UIComponentFiles   []string
	AgentSdkFiles      []string
	HTTPRouteFiles     []string
	HasResilienceGuard bool
	HasEvalSuite       bool
	HasBrowserE2e      bool
}

type SuggestImports struct {
	Code      rt.Map[string, rt.Set[string]]
	Tested    rt.Set[string]
	TestStems rt.Set[string]
	Systems   rt.Map[string, rt.Set[string]]
	Counts    rt.Map[string, int]
}

func suggestCodeRules() rt.Map[string, Pattern] {
	rules := promptDiffRules()
	rules.Insert("agent_sdk", compileRule("\\b(?:openai|anthropic|@google/genai|langchain|langgraph|@modelcontextprotocol|generateText|streamText|McpServer)\\b"))
	rules.Insert("http_route", compileRule(`\b(?:FastAPI|APIRouter|Hono|express\s*\(|axum::Router|NextResponse|createServer)\b|@(?:app|router)\.(?:post|put|delete|patch)\b`))
	rules.Insert("resilience", compileRule(`(?i)\b(?:idempoten|rate[_-]?limit|ratelimit|zod|pydantic|BaseModel|AbortSignal\.timeout|retry)\b`))
	rules.Insert("debt_marker", compileRule(`\b(TODO|FIXME|HACK|XXX)\b[:\s]*(.*)`))
	rules.Insert("import_py", compileRule(`(?:^|\n)\s*(?:from|import)\s+([A-Za-z0-9_.]+)`))
	rules.Insert("require_js", compileRule(`\brequire\(\s*['"]([^'"]+)['"]\s*\)`))
	rules.Insert("from_js", compileRule(`\bfrom\s+['"]([^'"]+)['"]`))
	rules.Insert("quoted_code_file", compileRule(`['"]([A-Za-z0-9_./\\-]+\.(?:py|ts|tsx|js|jsx|mjs|cjs|go|rs|cs))['"]`))
	rules.Insert("from_import_py", compileRule(`(?:^|\n)\s*from\s+([A-Za-z0-9_.]+)\s+import\s+([A-Za-z0-9_,\s]+)`))
	return rules
}

func suggestStem(path string) string {
	name, _ := rt.FileName(path)
	dot, ok := rt.FindLast(name, ".")
	if !ok {
		dot = len(name)
	}
	if dot == 0 {
		return rt.AsciiLower(name)
	}
	return rt.AsciiLower(name[:dot])
}

func suggestImportName(raw string) string {
	clean := rt.Replace(raw, "\\", "/")
	end := len(clean)
	for end > 0 && clean[end-1] == 47 {
		end--
	}
	path := clean[:end]
	if !strings.Contains(path, "/") {
		v, v2 := rt.FindLast(path, ".")
		if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
			return suggestStem(path[result.Value+1 : len(path)])
		}
	}
	return suggestStem(path)
}

// Each imported stem contributes once per source file, even when several
// import patterns match the same statement.
func suggestImports(rules rt.Map[string, Pattern], text string) rt.Set[string] {
	var stems rt.Set[string]
	for _, name := range []string{"import_py", "require_js", "from_js", "quoted_code_file"} {
		for _, hit := range captures(rules, name, text) {
			leaf := suggestImportName(hit.Groups[1])
			if len(leaf) >= 3 {
				stems.Insert(leaf)
			}
		}
	}
	for _, hit := range captures(rules, "from_import_py", text) {
		for _, part := range rt.Split(hit.Groups[1], ".") {
			if len(part) >= 3 {
				stems.Insert(rt.AsciiLower(part))
			}
		}
	}
	return stems
}

func suggestRegister(sets *rt.Map[string, rt.Set[string]], key, name string) {
	entries, _ := sets.GetClone(key)
	entries.Insert(name)
	sets.Insert(key, entries)
}

func suggestTestImports(graph *SuggestImports, parent string, imports rt.Set[string]) {
	graph.Tested.Insert(parent)
	v, _ := rt.FileName(parent)
	name := rt.AsciiLower(v)
	if ciIn([]string{"tests", "test", "__tests__", "spec"}, name) && strings.Contains(parent, "/") {
		graph.Tested.Insert(graphParent(parent))
	}
	for _, stem := range imports.Items() {
		graph.TestStems.Insert(stem)
	}
}

func suggestSourceImports(graph *SuggestImports, parent, rel string, imports rt.Set[string]) {
	stem := suggestStem(rel)
	if !ciIn([]string{"__init__", "index", "main", "types", "mod", "util", "utils"}, stem) {
		suggestRegister(&graph.Systems, stem, suggestSubsystem(rel))
	}
	suggestRegister(&graph.Code, parent, stem)
	for _, key := range imports.Items() {
		n, _ := graph.Counts.Get(key)
		graph.Counts.Insert(key, n+1)
	}
}

func suggestUntested(graph SuggestImports) []string {
	var result []string
	for _, dir := range slices.Clone(graph.Code.Keys()) {
		if suggestAux(dir) || graph.Tested.Has(dir) || graph.Tested.Has(graphParent(dir)) {
			continue
		}
		found := graph.Code.Lookup(dir)
		if found == nil {
			continue
		}
		stems := *found
		var tested bool
		found2 := false
		for _, stem := range stems.Items() {
			if !ciIn([]string{"__init__", "index", "main", "types"}, stem) && graph.TestStems.Has(stem) {
				tested = true
				found2 = true
				break
			}
		}
		if !found2 {
			tested = false
		}
		if !tested {
			result = append(result, dir)
		}
	}
	rt.Sort(result)
	return result
}

type SuggestRank struct {
	Path  string
	Lines int
	Aux   bool
	Score float64
}

func suggestRankModules(info *SuggestCode, graph SuggestImports) {
	for _, key := range slices.Clone(graph.Systems.Keys()) {
		hits, ok := graph.Counts.Get(key)
		if !ok {
			continue
		}
		found := graph.Systems.Lookup(key)
		if found == nil {
			continue
		}
		systems := *found
		for _, name := range systems.Items() {
			prev, _ := info.SubsystemFanIn.Get(name)
			info.SubsystemFanIn.Insert(name, prev+hits)
		}
	}
	var ranks []SuggestRank
	for _, item := range info.CoreModules {
		fan, _ := info.SubsystemFanIn.Get(suggestSubsystem(item.A))
		ranks = append(ranks, SuggestRank{Path: item.A, Lines: item.B, Aux: suggestAux(item.A), Score: float64(item.B) * (1.0 + 0.08*float64(fan))})
	}
	slices.SortStableFunc(ranks, func(a SuggestRank, b SuggestRank) int {
		if a.Aux != b.Aux {
			if a.Aux {
				return 1
			}
			return -1
		}
		if a.Score > b.Score {
			return -1
		}
		if a.Score < b.Score {
			return 1
		}
		if a.Path < b.Path {
			return -1
		}
		if a.Path > b.Path {
			return 1
		}
		return 0
	})
	info.CoreModules = []rt.Tuple2[string, int]{}
	for i := range min(len(ranks), 25) {
		info.CoreModules = append(info.CoreModules, rt.Tuple2[string, int]{A: ranks[i].Path, B: ranks[i].Lines})
	}
}

func suggestUIFile(rel, ext string) bool {
	if ciIn([]string{"tsx", "jsx", "vue", "svelte"}, ext) {
		return true
	}
	return rewardUnder(rel, []string{"ui", "components", "pages", "app", "frontend"})
}

func suggestCodeLines(info *SuggestCode, rules rt.Map[string, Pattern], rel string, ext, text string) {
	ui := suggestUIFile(rel, ext)
	smells := slices.Contains(promptJsExts, ext) && !suggestAux(rel)
	count := 0
	nonempty := 0
	for _, line := range rt.Lines(text) {
		count++
		if rt.Trim(line) == "" {
			continue
		}
		nonempty++
		if found := promptCommentBody(rules, ext, line); found != nil {
			if len(info.Debt) >= 80 {
				continue
			}
			markers := captures(rules, "debt_marker", *found)
			suggestMarker(info, rel, count, line, markers)
		} else if smells && len(info.RepoSmells) < 80 {
			kind := promptWorkaround(rules, line)
			if kind == "" || !ui && kind != "unsafe-type-escape" {
				continue
			}
			row := "{\"path\":" + jsonx.Encode(rel) + ",\"line\":" + strconv.Itoa(count) + ",\"kind\":" + jsonx.Encode(kind) + "}"
			v, err := jsonx.Parse(row)
			if err != nil {
				v = jsonx.Value{}
			}
			info.RepoSmells = append(info.RepoSmells, v)
		}
	}
	if nonempty >= 2 {
		v, _ := rt.FileName(rel)
		if v != "__init__.py" {
			info.CoreModules = append(info.CoreModules, rt.Tuple2[string, int]{A: rel, B: count})
		}
	}
}

func suggestMarker(info *SuggestCode, rel string, count int, line string, markers []Hit) {
	if !(len(markers) == 0) {
		marker := markers[0].Groups[1]
		excerpt := firstChars(rt.Trim(line), 120)
		row := "{\"path\":" + jsonx.Encode(rel) + ",\"line\":" + strconv.Itoa(count) + ",\"marker\":" + jsonx.Encode(marker) + ",\"excerpt\":" + jsonx.Encode(excerpt) + "}"
		v, err := jsonx.Parse(row)
		if err != nil {
			v = jsonx.Value{}
		}
		info.Debt = append(info.Debt, v)
	}
}

func suggestSource(info *SuggestCode, graph *SuggestImports, rules rt.Map[string, Pattern], parent, rel string, imports rt.Set[string], ext, text string) {
	suggestSourceImports(graph, parent, rel, imports)
	if !suggestAux(rel) {
		if ciIn([]string{"tsx", "vue", "svelte"}, ext) {
			info.UIComponentFiles = append(info.UIComponentFiles, rel)
		}
		if matches(rules, "agent_sdk", text) {
			info.AgentSdkFiles = append(info.AgentSdkFiles, rel)
		}
		if matches(rules, "http_route", text) {
			info.HTTPRouteFiles = append(info.HTTPRouteFiles, rel)
		}
	}
	if matches(rules, "resilience", text) {
		info.HasResilienceGuard = true
	}
	suggestCodeLines(info, rules, rel, ext, text)
}

func suggestCode(h *Host, root string, files []string) SuggestCode {
	rules := suggestCodeRules()
	info := SuggestCode{}
	graph := SuggestImports{}
	for _, rel := range files {
		low := rt.AsciiLower(rel)
		if strings.Contains(low, "eval") || strings.Contains(low, "bench") {
			info.HasEvalSuite = true
		}
		if strings.Contains(low, "playwright") || strings.Contains(low, "cypress") || strings.Contains(low, ".e2e.") {
			info.HasBrowserE2e = true
		}
		ext, _ := rt.Extension(low)
		if !slices.Contains(promptCodeExts, ext) {
			continue
		}
		info.CodeFileCount++
		parent := graphParent(rel)
		if parent == "" {
			parent = "."
		}
		path := nativeJoin(root, rel)
		meta, err := h.Fs.Stat(path)
		if err != nil {
			continue
		}
		if meta.Len > 512000 {
			continue
		}
		text, err := h.Fs.ReadText(path)
		if err != nil {
			continue
		}
		imports := suggestImports(rules, text)
		if matches(rules, "test_path", rel) {
			suggestTestImports(&graph, parent, imports)
			continue
		}
		suggestSource(&info, &graph, rules, parent, rel, imports, ext, text)
	}
	suggestRankModules(&info, graph)
	info.UntestedDirs = suggestUntested(graph)
	return info
}
