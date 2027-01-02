package dmb

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type privateAddressDNS struct{}

func (privateAddressDNS) Resolve(string) ([]string, error) { return []string{"127.0.0.1"}, nil }

type offlineSearchProcess struct {
	sys.Process
	body  string
	calls *atomic.Int32
}

func (p offlineSearchProcess) Run(sys.Command) (sys.Output, error) {
	if p.body == "" {
		p.calls.Add(1)
		return sys.Output{}, sys.Nonzero{Output: sys.Output{Stderr: "offline fixture"}}
	}
	return sys.Output{Stdout: p.body}, nil
}

func TestTrendingStaleSearchPreservesCatalog(t *testing.T) {
	h := LiveHost()
	h.Env, h.Fs, h.Stdio, h.DNS = sys.NewEnv(), sys.NewMemFs(), sys.CaptureStdio(), privateAddressDNS{}
	var calls atomic.Int32
	h.Process = offlineSearchProcess{calls: &calls}
	const original = `{"updated":"2026-12-01","repos":{"example/agent":{"name":"example/agent","url":"https://github.com/example/agent","stars":35}}}` + "\n"
	if err := h.Fs.MakeDirAll("/catalog"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/catalog/catalog.json", original); err != nil {
		t.Fatal(err)
	}
	pkg, curlDir, curl := "/package", "/usr/bin", "curl"
	if sys.Target() == sys.Windows {
		pkg, curlDir, curl = "C:/package", "C:/Windows/System32", "curl.exe"
	}
	h.Env.Set("DMB_PACKAGE_ROOT", pkg)
	for _, dir := range []string{curlDir, nativeJoin(pkg, "plugins/deepmodebot"), nativeJoin(pkg, "native/data")} {
		if err := h.Fs.MakeDirAll(dir); err != nil {
			t.Fatal(err)
		}
	}
	for path, text := range map[string]string{
		nativeJoin(curlDir, curl):                           "",
		nativeJoin(pkg, "package.json"):                     `{"name":"deepmodebot","version":"` + dmbVersion + `"}`,
		nativeJoin(pkg, "native/data/repo-references.json"): `{"repositories":[]}`,
	} {
		if err := h.Fs.WriteText(path, text); err != nil {
			t.Fatal(err)
		}
	}
	code := trendingLookup(h, "find", TrendingOptions{Dir: "/catalog", Fixed: true, JSON: true, Terms: []string{"agent"}, Req: TrendingRequest{Base: trendingAPI, Limit: 20}}, "2027-01-01")
	out, _ := h.Stdio.StdoutText()
	diag, _ := h.Stdio.StderrText()
	if code != 0 || !strings.Contains(out, `"example/agent"`) || !strings.Contains(diag, "offline fixture") ||
		!strings.Contains(diag, "searching the stale catalog") || calls.Load() != int32(len(trendingCsv(trendingTopics))+2) {
		t.Fatalf("find: code=%d calls=%d stdout=%s stderr=%s", code, calls.Load(), out, diag)
	}
	if got, err := h.Fs.ReadText("/catalog/catalog.json"); err != nil || got != original {
		t.Fatalf("stale catalog changed: %q, %v", got, err)
	}
}

func TestTrendingFreshnessAndPublishedAdoption(t *testing.T) {
	const today = "2027-01-02"
	catalog := func(date, revision string) Catalog {
		return trendingParseCatalog(`{"updated":"` + date + `","reference_revision":"` + revision + `","repos":{"example/agent":{"name":"example/agent","url":"https://github.com/example/agent"}}}`)
	}
	current, yesterday, different := catalog(today, "r"), catalog("2027-01-01", "r"), catalog(today, "old")
	if trendingStale(current, today, "r") || !trendingStale(yesterday, today, "r") || !trendingStale(different, today, "r") {
		t.Fatal("freshness must consider the day and bundled reference revision")
	}
	if !trendingAdoptable(yesterday, current, today, "r") || !trendingAdoptable(current, current, today, "r") ||
		trendingAdoptable(yesterday, yesterday, today, "r") || trendingAdoptable(yesterday, different, today, "r") ||
		!trendingAdoptable(Catalog{}, different, today, "r") || trendingAdoptable(Catalog{}, Catalog{}, today, "r") {
		t.Fatal("published adoption crossed a freshness, reference, or nonempty boundary")
	}
}

func TestTrendingRollingDiscoveryKeepsRepositoryTopics(t *testing.T) {
	req := trendingDiscovery(TrendingRequest{}, "2027-01-01")
	want := []TrendingQuery{
		{"new-this-week", "claude OR mcp OR agent OR llm OR skills is:public created:>=2026-12-25 stars:>=30"},
		{"new-this-month", "claude OR mcp OR agent OR llm OR skills is:public created:>=2026-12-02 stars:>=200"},
	}
	if !slices.Equal(req.Queries, want) {
		t.Fatalf("discovery queries: %+v", req.Queries)
	}
	const body = `{"items":[{"full_name":"example/agent","html_url":"https://github.com/example/agent","topics":["local-first"],"private":false},{"full_name":"example/private","html_url":"https://github.com/example/private","private":true}]}`
	h := &Host{Host: sys.Host{Process: offlineSearchProcess{body: body}}}
	rows, err := trendingFetchOne(h, TrendingJob{Request: RepoRequest{Gh: true}, FoundBy: "new-this-week"})
	if err != nil || len(rows) != 1 {
		t.Fatalf("public discovery: %v, %v", rows, err)
	}
	catalog := trendingParseCatalog(`{"repos":{}}`)
	trendingMergeItems(&catalog, rows, "2027-01-01")
	got, _ := catalog.Repos.Get("example/agent")
	if !slices.Equal(got.Topics, []string{"local-first"}) || !slices.Equal(got.SeenIn, []string{"github-search:new-this-week"}) {
		t.Fatalf("discovered repository: %+v", got)
	}
}

func TestDocumentationDiffRoundTripAndRestamps(t *testing.T) {
	const base = "https://docs.example.invalid/"
	source := DocSource{Name: "one", URL: base + "llms.txt", Prefix: base, Skill: "agent-harnesses"}
	state := DocState{Updated: new("2027-01-02")}
	first := docPages("- [Agent](/agent): old\n- [Old](/old)\n- [Agent API](/agent/api)\n- [Other](https://elsewhere.invalid/agent)", source)
	if len(first) != 3 || len(docDiff(&state, "one", first, "2027-01-01")) != 0 {
		t.Fatalf("first fetch is inventory: %+v", state)
	}
	second := docPages("- [Agent](/agent): changed\n- [Agent API](/agent/api)\n- [New](/new)", source)
	state.Changes = docDiff(&state, "one", second, "2027-01-02")
	if len(state.Changes) != 3 || state.Changes[0].Kind != "new" || state.Changes[1].Kind != "changed" || state.Changes[2].Kind != "removed" {
		t.Fatalf("index changes: %+v", state.Changes)
	}
	docDiff(&state, "other", map[string]DocPage{base + "agent-other": {Stamp: "one"}}, "2027-01-02")
	h := &Host{Host: sys.Host{Fs: sys.NewMemFs()}}
	if err := docSave(h, "/docs", state); err != nil {
		t.Fatal(err)
	}
	state = docLoad(h, "/docs/docs.json")
	got := docSearch(state, []string{"AGENT"}, 2, []string{"one"})
	if len(got) != 2 || got[0].Kind != "changed" || got[0].URL != base+"agent" || got[1].Kind != "page" || got[1].URL != base+"agent/api" {
		t.Fatalf("saved searchable changes and pages: %+v", got)
	}
	before, after := make(map[string]DocPage), make(map[string]DocPage)
	for i := range 20 {
		address := fmt.Sprintf("%spage/%d", base, i)
		before[address], after[address] = DocPage{Stamp: "2026-12-31"}, DocPage{Stamp: "2027-01-01"}
	}
	after[base+"new"] = DocPage{Stamp: "2027-01-01"}
	docDiff(&state, "bulk", before, "2026-12-31")
	got = docDiff(&state, "bulk", after, "2027-01-01")
	if len(got) != 1 || got[0].Kind != "new" || got[0].URL != base+"new" {
		t.Fatalf("bulk restamp: %+v", got)
	}
}

func TestBundledDocumentationSourcesResolveShippedSkills(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	h := LiveHost()
	h.Env = sys.NewEnv()
	h.Env.Set("DMB_PACKAGE_ROOT", root)
	sources, err := docSources(h)
	if err != nil || len(sources) == 0 {
		t.Fatalf("bundled sources: %v, %v", sources, err)
	}
	names, err := docSkillSources("agent-harnesses", sources)
	if err != nil || !slices.Contains(names, "mcp") || slices.Contains(names, "cloudflare-agents") {
		t.Fatalf("skill source selection: %v, %v", names, err)
	}
	_, err = docSkillSources("missing", sources)
	if err == nil || !strings.Contains(trendingError(err), "agent-harnesses") {
		t.Fatalf("unknown skill hint: %v", err)
	}
	state := DocState{Updated: new("2027-01-02"), Errors: map[string]string{"mcp": "offline"}}
	if !docCurrent(state, []DocSource{{Name: "mcp"}}, "2027-01-02") || docCurrent(state, []DocSource{{Name: "mcp"}, {Name: "added"}}, "2027-01-02") {
		t.Fatal("a failed source is current for the day but a newly added source is due")
	}
	for _, source := range sources {
		if !fileExists(h, filepath.Join(root, "plugins/deepmodebot/skills", source.Skill, "SKILL.md")) {
			t.Errorf("source %s refers to unshipped skill %s", source.Name, source.Skill)
		}
	}
}

func TestDocumentationEgressRequiresExplicitHTTPSHost(t *testing.T) {
	h := &Host{Host: sys.Host{Env: sys.NewEnv()}}
	for _, url := range []string{"http://docs.example.invalid/llms.txt", "https://other.example.invalid/llms.txt", "https://docs.example.invalid:8443/llms.txt"} {
		if _, err := netTarget(h, url, "docs.example.invalid"); err == nil {
			t.Fatalf("unexpected egress approval for %s", url)
		}
	}
	const index = "https://docs.example.invalid/llms.txt"
	if _, err := netTarget(h, index); err == nil {
		t.Fatal("documentation host was available outside the documentation allowlist")
	}
	if _, err := netTarget(h, index, "docs.example.invalid"); err != nil {
		t.Fatal(err)
	}
}

func TestCandidateRankAndUnknownMetadata(t *testing.T) {
	input, err := jsonx.Parse(`[{"name":"z/one","description_excerpt":"runtime","license_id_observed":null,"archived":false,"fork":null},{"name":"b/runtime-agent"},{"name":"A/runtime"},{"name":"x/no-match"}]`)
	if err != nil {
		t.Fatal(err)
	}
	matches := candidateSearch(input.Items(), []string{"RUNTIME", "agent"})
	if len(matches) != 3 || matches[0].name != "b/runtime-agent" || matches[1].name != "a/runtime" || matches[2].name != "z/one" {
		t.Fatalf("candidate order: %+v", matches)
	}
	line := candidateLine(matches[2].row)
	if !strings.Contains(line, "license metadata: unknown (verify component terms)") || !strings.Contains(line, "archived: false; fork: unknown") {
		t.Fatalf("candidate text: %s", line)
	}
}
