package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const trendingTopics = "agent-skills,claude-skills,claude-code,mcp,mcp-server,ai-agents"

type TrendingOptions struct {
	Dir, Skill string
	Req        TrendingRequest
	JSON       bool
	Offline    bool
	NoRefresh  bool
	Fixed      bool
	Custom     bool
	Terms      []string
}

func trendingValue(opts *TrendingOptions, sub string, token, val string, limit int, update bool) bool {
	if token == "--limit" {
		v, err := rt.ParseCount(val)
		if err != nil {
			v = limit
		}
		opts.Req.Limit = v
	} else if token == "--out" && sub != "org" {
		opts.Dir, opts.Fixed = val, true
	} else if sub == "docs" && token == "--skill" {
		opts.Skill = val
	} else if update && token == "--topics" {
		opts.Req.Topics, opts.Custom = trendingCsv(val), true
	} else if update && token == "--orgs" {
		opts.Req.Orgs, opts.Custom = trendingCsv(val), true
	} else if update && token == "--api-base" {
		opts.Req.Base = val
	} else if sub != "org" || token != "--days" && token != "--min-stars" {
		return false
	}
	return true
}

func trendingOptions(h *Host, sub string, args []string) TrendingOptions {
	update := sub == "update"
	var limit int
	if update {
		limit = 10
	} else if sub == "org" {
		limit = 25
	} else {
		limit = 20
	}
	opts := TrendingOptions{Dir: trendingDir(h), Req: TrendingRequest{Limit: limit, Base: trendingAPI}}
	if update {
		opts.Req.Topics = trendingCsv(trendingTopics)
	}
	i := 0
	for i < len(args) {
		token := args[i]
		i++
		if token == "--json" {
			opts.JSON = true
			continue
		}
		if token == "--offline" {
			opts.Offline = true
			continue
		}
		if token == "--no-refresh" {
			opts.NoRefresh = true
			continue
		}
		if !strings.HasPrefix(token, "-") {
			if sub == "org" {
				opts.Req.Orgs = append(opts.Req.Orgs, trendingOrg(token))
			} else {
				opts.Terms = append(opts.Terms, token)
			}
			continue
		}
		if i == len(args) {
			continue
		}
		val := args[i]
		if !trendingValue(&opts, sub, token, val, limit, update) {
			continue
		}
		i++
	}
	return opts
}

func trendingUpdate(h *Host, opts TrendingOptions, today string) (string, error) {
	path := nativeJoin(opts.Dir, "catalog.json")
	cat := trendingLoadCatalog(h, path)
	n, err := trendingMergeReferences(h, &cat, today)
	if err != nil {
		return "", err
	}
	cat.Sources.Insert("reference-library", strconv.Itoa(n)+" repos")
	if opts.Offline {
		cat.Updated = new(today)
	} else if err := trendingMergeDiscovery(h, &cat, opts, today); err != nil {
		return "", err
	}
	if err := trendingSave(h, opts.Dir, cat, today); err != nil {
		return "", err
	}
	return "updated " + path + " (" + strconv.Itoa(cat.Repos.Len()) + " repos)", nil
}

func trendingMergeDiscovery(h *Host, cat *Catalog, opts TrendingOptions, today string) error {
	req := opts.Req
	if !opts.Custom {
		req = trendingDiscovery(req, today)
	}
	out := trendingFetch(h, req)
	if out.Count == 0 && len(out.Errors) != 0 {
		return UsageError{Message: "no GitHub search succeeded, so the catalog is unchanged: " + out.Errors[0]}
	}
	cat.Sources.Insert("dmb-net", strconv.Itoa(out.Count)+" repos ("+strconv.Itoa(len(out.Errors))+" errors)")
	trendingMergeItems(cat, out.Repos, today)
	return nil
}

func trendingSave(h *Host, dir string, cat Catalog, today string) error {
	readme := trendingReadme(cat, today)
	json := prettyJSON(jsonx.Encode(cat))
	file := "catalog.json"
	if err := func() error {
		if err := h.Fs.MakeDirAll(dir); err != nil {
			return err
		}
		if err := h.Fs.WriteAtomic(nativeJoin(dir, file), []byte(json+"\n")); err != nil {
			return err
		}
		file = "README.md"
		if err := h.Fs.WriteAtomic(nativeJoin(dir, file), []byte(readme)); err != nil {
			return err
		}
		return nil
	}(); err != nil {
		failure := err.(sys.IoError)
		return UsageError{Message: "failed writing " + file + ": " + gateMapError(failure.Kind)}
	}
	return nil
}

func trendingList(cat Catalog, limit int) []CatalogEntry {
	var rows []CatalogEntry
	for _, row := range cat.Repos.Values() {
		rows = append(rows, rt.Clone(row))
	}
	slices.SortStableFunc(rows, trendingOrder)
	if len(rows) <= limit {
		return rows
	}
	return rt.Clone(rows[0:limit])
}

func trendingResults(h *Host, opts TrendingOptions, changes []DocChange, search bool, today string) {
	cat := trendingLoadCatalog(h, nativeJoin(opts.Dir, "catalog.json"))
	if cat.Repos.Len() == 0 {
		_, _ = trendingMergeReferences(h, &cat, today)
	}
	var entries []CatalogEntry
	if search {
		entries = trendingSearch(cat, opts.Terms, opts.Req.Limit)
	} else {
		entries = trendingList(cat, opts.Req.Limit)
	}
	if opts.JSON {
		rulesPrint(h, trendingResultsJSON(cat.Updated, opts.Terms, entries, changes, search))
		return
	}
	if search {
		path := nativeJoin(opts.Dir, "README.md")
		stamp := rt.Or(cat.Updated, "embedded")
		rulesPrint(h, "catalog updated "+stamp+" ("+path+"); "+strconv.Itoa(len(entries))+" matches for "+strings.Join(opts.Terms, " "))
	}
	for _, row := range entries {
		rulesPrint(h, trendingLine(row, nil)+" · ["+trendingCategory(row)+"]")
	}
	for _, change := range changes {
		rulesPrint(h, docLine(change))
	}
}

func trendingResultsJSON(updated *string, terms []string, entries []CatalogEntry, changes []DocChange, search bool) string {
	items := jsonx.Encode(entries)
	tail := "\"repos\":" + items
	switch {
	case search && len(changes) != 0:
		tail = "\"docs\":" + jsonx.Encode(changes) + ",\"query\":" + jsonx.Encode(terms) + ",\"results\":" + items
	case search:
		tail = "\"query\":" + jsonx.Encode(terms) + ",\"results\":" + items
	}
	return prettyJSON("{\"count\":" + strconv.Itoa(len(entries)) + "," + tail + ",\"updated\":" + jsonx.Encode(updated) + "}")
}

func trendingCLI(h *Host, args []string) (byte, error) {
	sub, ok := rt.At(args, 0)
	if !ok {
		sub = "help"
	}
	sub = rt.AsciiLower(sub)
	if sub == "help" || ciIn(args, "--help") || ciIn(args, "-h") {
		rulesPrint(h, strings.Join([]string{
			"Usage:",
			"dmb trending list [--out DIR] [--limit 20] [--json]",
			"dmb trending search|find <terms...> [--out DIR] [--limit 20] [--no-refresh] [--json]",
			"dmb trending expand <repo|terms...> [--prompt TEXT] [--out DIR] [--limit 5] [--offline] [--json]",
			"dmb trending candidates <terms...> [--limit 20] [--json]",
			"dmb trending update [--out DIR] [--topics t1,t2] [--orgs o1,o2] [--limit 10] [--api-base URL] [--offline]",
			"dmb trending docs [terms...] [--skill NAME] [--out DIR] [--limit 20] [--no-refresh] [--json]",
			"dmb trending org <orgs...> [--limit 25] [--permissive-only] [--json]",
		}, "\n"))
		return 0, nil
	}
	switch sub {
	case "expand":
		return trendingExpand(h, args[1:], repoToday(h))
	case "list", "find", "search", "update", "org", "docs", "candidates":
		return trendingCatalogCLI(h, sub, trendingOptions(h, sub, args[1:]), repoToday(h)), nil
	default:
		return trendingNetCLI(h, args), nil
	}
}

func trendingCatalogCLI(h *Host, sub string, opts TrendingOptions, today string) byte {
	switch sub {
	case "search", "find", "docs":
		return trendingLookup(h, sub, opts, today)
	case "candidates":
		if len(opts.Terms) == 0 {
			h.Stdio.Eprintln("trending candidates: provide at least one search term")
			return 2
		}
		return trendingCandidates(h, opts)
	case "update":
		status, err := trendingUpdate(h, opts, today)
		if err != nil {
			failure := err.(UsageError)
			h.Stdio.Eprintln("trending update: " + failure.Message)
			return 1
		}
		rulesPrint(h, status)
	case "org":
		rulesPrint(h, trendingShow(trendingFetch(h, opts.Req), len(opts.Req.Orgs), opts.JSON))
	case "list":
		trendingResults(h, opts, nil, false, today)
	}
	return 0
}
