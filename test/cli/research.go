package main

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type ResearchCase struct {
	Local     GitFixture
	Exe       string
	Reference string
	Records   []jsonx.Value
	Requests  []SearchRequest
}

func compareRecords(label string, a, b []jsonx.Value) error {
	if err := require(len(a) == len(b), label+" record count differs"); err != nil {
		return err
	}
	var wrong []string
	for i := range len(a) {
		if !equivalent(a[i], b[i]) {
			wrong = append(wrong, label+" record "+strconv.Itoa(i)+" expected "+a[i].Encode()+", received "+b[i].Encode())
		}
	}
	if err := require(len(wrong) == 0, strings.Join(wrong, "\n")); err != nil {
		return err
	}
	return nil
}

const loopRoutine string = "Resolve routine decisions yourself. Use the closest verified project precedent or the smallest reversible option, implement it and run the check. Do not stop at a plan or a request for clarification. Never infer approval, obtain credentials, spend beyond limits, or take irreversible action. Continue independent work while a real authorization is outstanding.\n"

// Loop fields that Blood reports and the pinned reference predates.
func loopAddedField(key string, value jsonx.Value) bool {
	if key == "unpriced_worker" {
		return value.AsBool() != nil
	}
	if key == "frontmatter_sha256" || key == "manifest_sha256" {
		return digestText(rt.Or(value.AsString(), ""))
	}
	if key == "next_sprint" {
		return rt.Or(value.AsInt64(), 0) > 0
	}
	if key != "blocked_inventory" && key != "resolved_inventory" && key != "coverage_gaps" {
		return false
	}
	if !value.IsList() {
		return false
	}
	items := value.Items()
	for i := range len(items) {
		if items[i].AsString() == nil {
			return false
		}
	}
	return true
}

func loopShared(expected, actual jsonx.Value) (jsonx.Value, error) {
	if actual.IsList() {
		items := actual.Items()
		if !expected.IsList() {
			return actual, nil
		}
		other := expected.Items()
		if len(items) != len(other) {
			return actual, nil
		}
		var rows []string
		for i := range len(items) {
			v, err := loopShared(other[i], items[i])
			if err != nil {
				return jsonx.Value{}, err
			}
			rows = append(rows, v.Encode())
		}
		v, err := parse("[" + strings.Join(rows, ",") + "]")
		if err != nil {
			return jsonx.Value{}, err
		}
		return v, nil
	}
	if actual.IsString() {
		text := actual.Text()
		// Blood only accepts duplicates of delivered items, and its message says so.
		common := rt.Replace(text, "must match a slice or included inventory id", "must match a slice or inventory id")
		if !strings.Contains(rt.Or(expected.AsString(), ""), loopRoutine) {
			common = rt.Replace(common, loopRoutine, "")
		}
		// Blood goals may run without an iteration limit.
		limited := "frontmatter needs goal, protect, max_iterations\n"
		if strings.HasSuffix(rt.Or(expected.AsString(), ""), limited) {
			common = rt.Replace(common, "frontmatter needs goal, protect\n", limited)
		}
		v, err := parse(jsonx.Encode(common))
		if err != nil {
			return jsonx.Value{}, err
		}
		return v, nil
	}
	if !actual.IsObject() {
		return actual, nil
	}
	keys := actual.Keys()
	values := actual.Items()
	var fields []string
	for i := range len(keys) {
		var value jsonx.Value
		v2, v3 := expected.Get(keys[i])
		subject := rt.TryOK(v2, v3, rt.NotFound{})
		if subject.Err == nil {
			v4, err := loopShared(subject.Value, values[i])
			if err != nil {
				return jsonx.Value{}, err
			}
			value = v4
		} else {
			if loopAddedField(keys[i], values[i]) {
				continue
			}
			value = values[i]
		}
		fields = append(fields, jsonx.Encode(keys[i])+":"+value.Encode())
	}
	v2, err := parse("{" + strings.Join(fields, ",") + "}")
	if err != nil {
		return jsonx.Value{}, err
	}
	return v2, nil
}

func compareLoopRecords(label string, expected, actual []jsonx.Value) error {
	if err := require(len(expected) == len(actual), label+" record count differs"); err != nil {
		return err
	}
	var shared []jsonx.Value
	for i := range len(actual) {
		v, err := loopShared(expected[i], actual[i])
		if err != nil {
			return err
		}
		shared = append(shared, v)
	}
	if err := compareRecords(label, expected, shared); err != nil {
		return err
	}
	return nil
}

func jsonWithout(doc jsonx.Value, omit, extra []string) (jsonx.Value, error) {
	if !doc.IsObject() {
		return jsonx.Value{}, Failure{Message: "expected object"}
	}
	keys := doc.Keys()
	values := doc.Items()
	rows := slices.Clone(extra)
	for i := range len(keys) {
		if !slices.Contains(omit, keys[i]) {
			rows = append(rows, jsonx.Encode(keys[i])+":"+values[i].Encode())
		}
	}
	v, err := parse("{" + strings.Join(rows, ",") + "}")
	if err != nil {
		return jsonx.Value{}, err
	}
	return v, nil
}

func researchOutput(doc jsonx.Value, reference bool) (jsonx.Value, error) {
	var engine string
	if !reference {
		engine = "go"
	} else {
		v, v2 := doc.Get("papers")
		if rt.TryOK(v, v2, rt.NotFound{}).Err == nil {
			engine = "rust-tokio"
		} else {
			engine = "rust-tokio-multi-source"
		}
	}
	v3, err := field(doc, "engine")
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := require(rt.Equal(v3.AsString(), new(engine)), "wrong research engine"); err != nil {
		return jsonx.Value{}, err
	}
	v4, v5 := doc.Get("elapsed_ms")
	if result := rt.TryOK(v4, v5, rt.NotFound{}); result.Err == nil {
		if err := require(rt.Or(result.Value.AsInt64(), -1) >= 0, "invalid elapsed time"); err != nil {
			return jsonx.Value{}, err
		}
	}
	var extra []string
	v6, v7 := doc.Get("hits")
	if result2 := rt.TryOK(v6, v7, rt.NotFound{}); result2.Err == nil {
		var rows []string
		entries, err := arrayOf(result2.Value)
		if err != nil {
			return jsonx.Value{}, err
		}
		for i := range len(entries) {
			var hit jsonx.Value = entries[i]
			v8, err := field(hit, "source")
			if err != nil {
				return jsonx.Value{}, err
			}
			if rt.Equal(v8.AsString(), new("pypi")) {
				var license string
				if reference {
					license = "license= vulns=0"
				} else {
					license = "license="
				}
				v9, err := field(hit, "extra")
				if err != nil {
					return jsonx.Value{}, err
				}
				if err := require(rt.Equal(v9.AsString(), new(license)), "unexpected package metadata"); err != nil {
					return jsonx.Value{}, err
				}
				v10, err := jsonWithout(hit, []string{"extra"}, []string{})
				if err != nil {
					return jsonx.Value{}, err
				}
				rows = append(rows, v10.Encode())
			} else {
				rows = append(rows, hit.Encode())
			}
		}
		extra = append(extra, "\"hits\":["+strings.Join(rows, ",")+"]")
	}
	v8, err := jsonWithout(doc, []string{"engine", "elapsed_ms", "hits"}, extra)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v8, nil
}

func researchRun(h *Host, listener *sys.File, c *ResearchCase, args []string, n int, status byte, reference bool, suffix string) (jsonx.Value, error) {
	var exe string
	if reference {
		exe = c.Reference
	} else {
		exe = c.Exe
	}
	argv := slices.Clone(args)
	if args[1] != "cache-stats" {
		argv = append(argv, "--api-base")
		v, err := h.Net.LocalPort(listener)
		if err != nil {
			return jsonx.Value{}, err
		}
		argv = append(argv, "http://127.0.0.1:"+strconv.Itoa(int(v))+"/fixture/"+suffix)
	}
	server := LocalServer{API: "research", Second: false}
	r, err := localRun(h, listener, &server, c.Local, exe, argv, 30000000000)
	if err != nil {
		return jsonx.Value{}, err
	}
	if r.Status != status || len(server.Requests) != n {
		return jsonx.Value{}, Failure{Message: jsonx.Encode(args) + " expected " + strconv.Itoa(int(status)) + " and " + strconv.Itoa(n) + " calls, got " + strconv.Itoa(int(r.Status)) + " and " + strconv.Itoa(len(server.Requests)) + ": " + r.Out + " " + r.Err}
	}
	var keys []string
	c.Requests = []SearchRequest{}
	for _, req := range server.Requests {
		request, err := searchRequest(req)
		if err != nil {
			return jsonx.Value{}, err
		}
		keys = append(keys, searchKey(request))
		c.Requests = append(c.Requests, request)
	}
	rt.Sort(keys)
	v2, err := parse(jsonx.Encode(args))
	if err != nil {
		return jsonx.Value{}, err
	}
	c.Records = append(c.Records, v2)
	v3, err := parse(jsonx.Encode(keys))
	if err != nil {
		return jsonx.Value{}, err
	}
	c.Records = append(c.Records, v3)
	var errValue string
	if exe == c.Reference {
		errValue = rt.Replace(r.Err, "wikipedia, worldbank, zenodo)", "wikipedia, worldbank, x, zenodo)")
	} else {
		errValue = r.Err
	}
	v4, err := parse(jsonx.Encode(errValue))
	if err != nil {
		return jsonx.Value{}, err
	}
	c.Records = append(c.Records, v4)
	var output jsonx.Value
	if status != 0 || !slices.Contains(args, "--json") {
		v5, err := parse(jsonx.Encode(r.Out))
		if err != nil {
			return jsonx.Value{}, err
		}
		output = v5
	} else if args[1] == "cache-stats" {
		v5, err := parse(r.Out)
		if err != nil {
			return jsonx.Value{}, err
		}
		output = v5
	} else {
		v5, err := parse(r.Out)
		if err != nil {
			return jsonx.Value{}, err
		}
		v6, err := researchOutput(v5, exe == c.Reference)
		if err != nil {
			return jsonx.Value{}, err
		}
		output = v6
	}
	c.Records = append(c.Records, output)
	return output, nil
}

func researchSuite(h *Host, pair Pair, base string) error {
	listener, err := localListener(h)
	if err != nil {
		return err
	}
	defer func() {
		h.Net.CloseQuiet(listener)
	}()
	for _, label := range []string{"papers", "sources", "public metadata", "cache", "errors"} {
		root, err := fixture(h, base, label)
		if err != nil {
			return err
		}
		var expected []jsonx.Value
		for _, side := range []string{"reference", "candidate"} {
			var exe string
			if side == "reference" {
				exe = pair.Reference
			} else {
				exe = pair.Candidate
			}
			v, err := fixture(h, root, side)
			if err != nil {
				return err
			}
			v2, err := gitFixture(h, v)
			if err != nil {
				return err
			}
			c := ResearchCase{Local: v2, Exe: exe, Reference: pair.Reference}
			c.Local.Env = append(c.Local.Env, "DMB_RESEARCH_CACHE_DIR=fallback.db")
			c.Local.Env = append(c.Local.Env, "DMB_ALLOW_LOCAL_API_BASE=1")
			if side == "candidate" && label == "sources" {
				deep := ResearchCase{Local: rt.Clone(c.Local), Exe: c.Exe, Reference: c.Reference}
				args := []string{"research", "search", "--query", "deep", "--sources", "openalex", "--no-cache", "--json"}
				initial, err := researchRun(h, listener, &deep, args, 2, 0, false, "")
				if err != nil {
					return err
				}
				if err := count(initial, "total_hits", 125); err != nil {
					return err
				}
				if err := count(initial, "guard_scanned", 125); err != nil {
					return err
				}
				cases := []rt.Tuple3[string, int64, int]{rt.Tuple3[string, int64, int]{A: "40", B: 40, C: 1}, rt.Tuple3[string, int64, int]{A: "206", B: 206, C: 3}, rt.Tuple3[string, int64, int]{A: "300", B: 219, C: 3}}
				for _, item := range cases {
					result, err := researchRun(h, listener, &deep, extended(args, []string{"--limit", item.A}), item.C, 0, false, "")
					if err != nil {
						return err
					}
					if err := count(result, "total_hits", item.B); err != nil {
						return err
					}
					if err := count(result, "guard_scanned", item.B); err != nil {
						return err
					}
				}
			}
			if err := researchCases(h, listener, &c, label); err != nil {
				return err
			}
			if side == "reference" {
				expected = slices.Clone(c.Records)
			} else if err := compareRecords(label, expected, c.Records); err != nil {
				return err
			}
		}
		if err := h.Stdio.Write([]byte("ok: research " + label + "\n")); err != nil {
			return err
		}
	}
	return nil
}

func researchCases(h *Host, listener *sys.File, c *ResearchCase, label string) error {
	research := []string{"net", "research"}
	papers := []string{"net", "fetch-papers"}
	term := "notes & learning"
	school := "Example College"
	if label == "papers" {
		ids := []string{"2501.00001", "2501.00002", "2501.00003", "2501.00004", "2501.00005", "2501.00006", "2501.00007", "2501.00008", "2501.00009", "2501.00010", "2501.00011", "2501.00012"}
		output, err := researchRun(h, listener, c, extended(papers, []string{"--ids", strings.Join(ids, ","), "--query", term, "--limit", "14", "--json"}), 3, 0, false, "?kind=notes#fragment")
		if err != nil {
			return err
		}
		if err := count(output, "count", 13); err != nil {
			return err
		}
		v, err := field(output, "papers")
		if err != nil {
			return err
		}
		found, err := arrayOf(v)
		if err != nil {
			return err
		}
		if err := require(len(found) == 13, "wrong paper count"); err != nil {
			return err
		}
		for i := range 12 {
			v2, err := field(found[i], "id")
			if err != nil {
				return err
			}
			if err := require(rt.Equal(v2.AsString(), new(ids[i])), "wrong paper id"); err != nil {
				return err
			}
		}
		v2, err := field(found[12], "id")
		if err != nil {
			return err
		}
		if err := require(rt.Equal(v2.AsString(), new("2501.00999")), "wrong trailing paper"); err != nil {
			return err
		}
		v3, err := field(found[0], "authors")
		if err != nil {
			return err
		}
		v4, err := parse(`["Ada","Ben","Cam"]`)
		if err != nil {
			return err
		}
		if err := require(equivalent(v3, v4), "wrong authors"); err != nil {
			return err
		}
		v5, err := field(found[0], "categories")
		if err != nil {
			return err
		}
		v6, err := parse(`["cs.DL","cs.HC"]`)
		if err != nil {
			return err
		}
		if err := require(equivalent(v5, v6), "wrong categories"); err != nil {
			return err
		}
		v7, err := field(found[0], "title")
		if err != nil {
			return err
		}
		if err := require(strings.Contains(rt.Or(v7.AsString(), ""), "&"), "title lost ampersand"); err != nil {
			return err
		}
		for _, req := range c.Requests {
			if err := require(searchParam(req, "kind") == "notes" && searchParam(req, "max_results") == "14", "wrong paper query"); err != nil {
				return err
			}
		}
		if _, err := researchRun(h, listener, c, extended(papers, []string{"--query", term}), 1, 0, false, ""); err != nil {
			return err
		}
		if _, err := researchRun(h, listener, c, extended(papers, []string{"--ids", ids[0], "--json"}), 1, 0, false, ""); err != nil {
			return err
		}
		if _, err := researchRun(h, listener, c, extended(papers, []string{"--query", "absent"}), 1, 1, false, ""); err != nil {
			return err
		}
		if _, err := researchRun(h, listener, c, extended(papers, []string{"--query", "malformed"}), 1, 1, false, ""); err != nil {
			return err
		}
	} else if label == "sources" {
		shared := []string{"--query", term, "--sources", "openalex,crossref", "--university", school, "--peer-reviewed", "--since", "2024", "--limit", "4", "--no-cache"}
		filtered, err := researchRun(h, listener, c, extended(research, extended(shared, []string{"--json"})), 3, 0, false, "")
		if err != nil {
			return err
		}
		if err := count(filtered, "total_hits", 2); err != nil {
			return err
		}
		if err := count(filtered, "peer_reviewed_hits", 2); err != nil {
			return err
		}
		v, err := firstOf(filtered, "resolved_universities")
		if err != nil {
			return err
		}
		v2, err := field(v, "name")
		if err != nil {
			return err
		}
		if err := require(rt.Equal(v2.AsString(), new(school)), "wrong university"); err != nil {
			return err
		}
		university := false
		for _, req := range c.Requests {
			if strings.Contains(searchParam(req, "filter"), "I1234") {
				university = true
			}
		}
		if err := require(university, "university filter missing"); err != nil {
			return err
		}
		if _, err := researchRun(h, listener, c, extended([]string{"research", "search"}, shared), 3, 0, false, ""); err != nil {
			return err
		}
		fetched, err := researchRun(h, listener, c, extended(papers, extended(shared, []string{"--json"})), 3, 0, false, "")
		if err != nil {
			return err
		}
		if err := require(equivalent(fetched, filtered), "search aliases differ"); err != nil {
			return err
		}
		sources := []string{"openalex", "crossref", "semanticscholar", "openreview", "eric", "hal", "ror", "arxiv"}
		all, err := researchRun(h, listener, c, extended(research, []string{"--sources", strings.Join(sources, ","), "--query", term, "--limit", "25", "--json", "--no-cache"}), 8, 0, false, "")
		if err != nil {
			return err
		}
		v3, err := field(all, "sources_succeeded")
		if err != nil {
			return err
		}
		v4, err := parse(`["openalex","crossref","semanticscholar","openreview","eric","hal","ror","arxiv"]`)
		if err != nil {
			return err
		}
		if err := require(equivalent(v3, v4), "source order changed"); err != nil {
			return err
		}
		v5, err := field(all, "total_hits")
		if err != nil {
			return err
		}
		if err := require(rt.Or(v5.AsInt64(), 0) >= 9, "too few source hits"); err != nil {
			return err
		}
		if err := count(all, "retracted_hits", 1); err != nil {
			return err
		}
		v6, err := field(all, "guard_enabled")
		if err != nil {
			return err
		}
		if err := require(rt.Equal(v6.AsBool(), new(true)), "guard disabled"); err != nil {
			return err
		}
		pageSize := false
		for _, req2 := range c.Requests {
			if searchParam(req2, "per-page") == "25" {
				pageSize = true
			}
		}
		if err := require(pageSize, "explicit page size not honored"); err != nil {
			return err
		}
	} else if label == "public metadata" {
		data := []string{"europepmc", "pubmed", "clinicaltrials", "biorxiv", "zenodo", "datacite", "hf-papers", "hf-models", "hf-datasets"}
		output, err := researchRun(h, listener, c, extended(research, []string{"--query", "learning", "--sources", strings.Join(data, ","), "--limit", "3", "--no-cache", "--json"}), 10, 0, false, "")
		if err != nil {
			return err
		}
		v, err := field(output, "sources_succeeded")
		if err != nil {
			return err
		}
		v2, err := parse(`["europepmc","pubmed","clinicaltrials","biorxiv","zenodo","datacite","hf-papers","hf-models","hf-datasets"]`)
		if err != nil {
			return err
		}
		if err := require(equivalent(v, v2), "public source order changed"); err != nil {
			return err
		}
		if err := count(output, "total_hits", 10); err != nil {
			return err
		}
		pubmed := false
		bio := ""
		for _, req := range c.Requests {
			if strings.HasSuffix(req.Path, "/esummary.fcgi") {
				pubmed = searchParam(req, "id") == "123,007"
			}
			if strings.HasPrefix(req.Path, "/fixture/details/biorxiv/") {
				bio = req.Path
			}
		}
		if err := require(pubmed, "wrong PubMed IDs"); err != nil {
			return err
		}
		dates := rt.Split(bio, "/")
		if err := require(len(dates) == 8 && strings.HasSuffix(bio, "/0/json"), "malformed bioRxiv path"); err != nil {
			return err
		}
		d0, err := rt.ParseTime(dates[4] + "T00:00:00Z")
		if err != nil {
			return Failure{Message: "bad bioRxiv date"}
		}
		d1, err := rt.ParseTime(dates[5] + "T00:00:00Z")
		if err != nil {
			return Failure{Message: "bad bioRxiv date"}
		}
		if err := require(d1.Ns-d0.Ns == 30*86400000000000, "wrong bioRxiv date range"); err != nil {
			return err
		}
		empty, err := researchRun(h, listener, c, []string{"net", "research", "--query", "empty", "--sources", "pubmed", "--limit", "3", "--no-cache", "--json"}, 1, 0, false, "")
		if err != nil {
			return err
		}
		if err := count(empty, "total_hits", 0); err != nil {
			return err
		}
		code := []string{"ietf", "github-repos", "github-issues", "npm", "crates", "pypi", "deps-dev"}
		packages, err := researchRun(h, listener, c, extended(research, []string{"--query", "npm:@team/notes+~* example", "--sources", strings.Join(code, ","), "--limit", "3", "--no-cache", "--json"}), 7, 0, false, "")
		if err != nil {
			return err
		}
		v3, err := field(packages, "sources_succeeded")
		if err != nil {
			return err
		}
		v4, err := parse(`["ietf","github-repos","github-issues","npm","crates","pypi","deps-dev"]`)
		if err != nil {
			return err
		}
		if err := require(equivalent(v3, v4), "package source order changed"); err != nil {
			return err
		}
		if err := count(packages, "total_hits", 7); err != nil {
			return err
		}
		issueQuery := false
		for _, req2 := range c.Requests {
			if strings.HasSuffix(searchParam(req2, "q"), " is:issue is:open") {
				issueQuery = true
			}
		}
		if err := require(issueQuery, "GitHub issue qualifier missing"); err != nil {
			return err
		}
		web := []string{"federalregister", "worldbank", "hn", "stackexchange", "wikipedia", "wikidata"}
		reports, err := researchRun(h, listener, c, extended(research, []string{"--query", term, "--sources", strings.Join(web, ","), "--limit", "3", "--no-cache", "--json"}), 6, 0, false, "")
		if err != nil {
			return err
		}
		v5, err := field(reports, "sources_succeeded")
		if err != nil {
			return err
		}
		v6, err := parse(`["federalregister","worldbank","hn","stackexchange","wikipedia","wikidata"]`)
		if err != nil {
			return err
		}
		if err := require(equivalent(v5, v6), "web source order changed"); err != nil {
			return err
		}
		if err := count(reports, "total_hits", 6); err != nil {
			return err
		}
		federalTerm := false
		for _, req3 := range c.Requests {
			if searchParam(req3, "conditions[term]") == term {
				federalTerm = true
			}
		}
		if err := require(federalTerm, "Federal Register term missing"); err != nil {
			return err
		}
		invalid, err := researchRun(h, listener, c, extended(research, []string{"--query", "..", "--sources", "pypi", "--limit", "3", "--no-cache", "--json"}), 0, 0, false, "")
		if err != nil {
			return err
		}
		v7, err := firstOf(invalid, "source_errors")
		if err != nil {
			return err
		}
		v8, err := field(v7, "source")
		if err != nil {
			return err
		}
		if err := require(rt.Equal(v8.AsString(), new("pypi")), "invalid PyPI source not reported"); err != nil {
			return err
		}
	} else if label == "cache" {
		db := "papers.db"
		cache := []string{"--cache-dir", db}
		args := extended(research, []string{"--query", term, "--sources", "openalex,crossref", "--university", school, "--cache-dir", db, "--cache-ttl", "3600", "--limit", "5", "--json"})
		first, err := researchRun(h, listener, c, args, 3, 0, false, "")
		if err != nil {
			return err
		}
		if err := count(first, "cache_misses", 2); err != nil {
			return err
		}
		second, err := researchRun(h, listener, c, args, 0, 0, true, "")
		if err != nil {
			return err
		}
		if err := count(second, "cache_hits", 2); err != nil {
			return err
		}
		v, err := field(second, "hits")
		if err != nil {
			return err
		}
		v2, err := field(first, "hits")
		if err != nil {
			return err
		}
		if err := require(equivalent(v, v2), "cache hits differ"); err != nil {
			return err
		}
		statsValue, err := researchRun(h, listener, c, []string{"net", "cache-stats", "--cache-dir", db, "--json"}, 0, 0, false, "")
		if err != nil {
			return err
		}
		if err := count(statsValue, "total_entries", 3); err != nil {
			return err
		}
		changed := extended(args, []string{"--since", "2024"})
		changedFirst, err := researchRun(h, listener, c, changed, 2, 0, true, "")
		if err != nil {
			return err
		}
		if err := count(changedFirst, "cache_misses", 2); err != nil {
			return err
		}
		changedSecond, err := researchRun(h, listener, c, changed, 0, 0, false, "")
		if err != nil {
			return err
		}
		if err := count(changedSecond, "cache_hits", 2); err != nil {
			return err
		}
		dbpath := join(c.Local.Repo, db)
		rows, err := snapshotQuery(dbpath, "SELECT json_group_array(json_object('source',source,'query',query,'hit_count',hit_count,'payload_json',payload_json)) FROM research_cache ORDER BY source")
		if err != nil {
			return err
		}
		v3, err := arrayOf(rows)
		if err != nil {
			return err
		}
		if err := require(len(v3) == 5, "wrong cache row count"); err != nil {
			return err
		}
		valid, err := arrayOf(rows)
		if err != nil {
			return err
		}
		for i := range len(valid) {
			var row jsonx.Value = valid[i]
			v4, err := field(row, "hit_count")
			if err != nil {
				return err
			}
			ok := rt.Or(v4.AsInt64(), 0) > 0
			if ok {
				v5, err := field(row, "payload_json")
				if err != nil {
					return err
				}
				v6, err := parse(rt.Or(v5.AsString(), ""))
				if err != nil {
					return err
				}
				ok = !rt.Equal(v6, jsonx.Value{})
			}
			if err := require(ok, "invalid cache payload"); err != nil {
				return err
			}
		}
		if err := seed(dbpath, "UPDATE research_cache SET expires_at_epoch=0 WHERE source='openalex'"); err != nil {
			return err
		}
		expired, err := researchRun(h, listener, c, []string{"net", "cache-stats", "--cache-dir", db, "--json"}, 0, 0, false, "")
		if err != nil {
			return err
		}
		if err := count(expired, "expired_entries", 2); err != nil {
			return err
		}
		updated, err := researchRun(h, listener, c, args, 1, 0, false, "")
		if err != nil {
			return err
		}
		if err := count(updated, "cache_misses", 1); err != nil {
			return err
		}
		if err := count(updated, "cache_hits", 1); err != nil {
			return err
		}
		if _, err := researchRun(h, listener, c, extended([]string{"research", "cache-stats"}, cache), 0, 0, false, ""); err != nil {
			return err
		}
		cleared, err := researchRun(h, listener, c, []string{"net", "cache-stats", "--cache-dir", db, "--json", "--clear"}, 0, 0, false, "")
		if err != nil {
			return err
		}
		if err := count(cleared, "total_entries", 0); err != nil {
			return err
		}
	} else if label == "errors" {
		selected := extended(research, []string{"--sources", "openalex", "--no-cache", "--limit", "5", "--json"})
		retry, err := researchRun(h, listener, c, extended(selected, []string{"--query", "retry"}), 2, 0, false, "")
		if err != nil {
			return err
		}
		if err := count(retry, "total_hits", 3); err != nil {
			return err
		}
		mixed, err := researchRun(h, listener, c, []string{"net", "research", "--query", "busy", "--sources", "openalex,crossref", "--limit", "5", "--json", "--no-cache"}, 4, 0, false, "")
		if err != nil {
			return err
		}
		v, err := field(mixed, "sources_succeeded")
		if err != nil {
			return err
		}
		v2, err := parse("[\"openalex\"]")
		if err != nil {
			return err
		}
		if err := require(equivalent(v, v2), "retry source success mismatch"); err != nil {
			return err
		}
		v3, err := firstOf(mixed, "source_errors")
		if err != nil {
			return err
		}
		v4, err := field(v3, "source")
		if err != nil {
			return err
		}
		if err := require(rt.Equal(v4.AsString(), new("crossref")), "missing crossref error"); err != nil {
			return err
		}
		if _, err := researchRun(h, listener, c, []string{"net", "research", "--sources", "openalex", "--query", "absent", "--limit", "5", "--no-cache"}, 1, 0, false, ""); err != nil {
			return err
		}
		invalidOptions := [][]string{[]string{"--preset", "unknown"}, []string{"--cache-ttl", "0"}, []string{"--since", "later"}, []string{"--limit", "none"}, []string{"--sources", "unknown"}}
		for _, args := range invalidOptions {
			if _, err := researchRun(h, listener, c, extended(research, extended([]string{"--query", term}, args)), 0, 1, false, ""); err != nil {
				return err
			}
		}
		if _, err := researchRun(h, listener, c, research, 0, 1, false, ""); err != nil {
			return err
		}
		if _, err := researchRun(h, listener, c, papers, 0, 1, false, ""); err != nil {
			return err
		}
		if _, err := researchRun(h, listener, c, extended(papers, []string{"--query", term, "--limit", "0"}), 0, 1, false, ""); err != nil {
			return err
		}
		env := rt.Take(&c.Local.Env)
		for _, item := range env {
			if !strings.HasPrefix(item, "DMB_ALLOW_LOCAL_API_BASE=") {
				c.Local.Env = append(c.Local.Env, item)
			}
		}
		if _, err := researchRun(h, listener, c, extended(papers, []string{"--query", term}), 0, 1, false, ""); err != nil {
			return err
		}
		if _, err := researchRun(h, listener, c, extended(selected, []string{"--query", term}), 0, 1, false, ""); err != nil {
			return err
		}
	}
	return nil
}
