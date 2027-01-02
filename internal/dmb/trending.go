package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type TrendingOptions struct {
	Dir     string
	Req     TrendingRequest
	JSON    bool
	Offline bool
	Terms   []string
}

func trendingValue(opts *TrendingOptions, sub string, token, val string, limit int, update bool) bool {
	if token == "--limit" {
		v, err := rt.ParseCount(val)
		if err != nil {
			v = limit
		}
		opts.Req.Limit = v
	} else if token == "--out" && sub != "org" {
		opts.Dir = val
	} else if update && token == "--topics" {
		opts.Req.Topics = trendingCsv(val)
	} else if update && token == "--orgs" {
		opts.Req.Orgs = trendingCsv(val)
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
		opts.Req.Topics = trendingCsv("agent-skills,claude-skills,claude-code,mcp,mcp-server,ai-agents")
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
	} else {
		out := trendingFetch(h, opts.Req)
		cat.Sources.Insert("dmb-net", strconv.Itoa(out.Count)+" repos ("+strconv.Itoa(len(out.Errors))+" errors)")
		trendingMergeItems(&cat, out.Repos, today)
	}
	readme := trendingReadme(cat, today)
	json := prettyJSON(jsonx.Encode(cat))
	file := "catalog.json"
	if err := func() error {
		if err := h.Fs.MakeDirAll(opts.Dir); err != nil {
			return err
		}
		if err := h.Fs.WriteAtomic(path, []byte(json+"\n")); err != nil {
			return err
		}
		file = "README.md"
		if err := h.Fs.WriteAtomic(nativeJoin(opts.Dir, file), []byte(readme)); err != nil {
			return err
		}
		return nil
	}(); err != nil {
		failure := err.(sys.IoError)
		return "", UsageError{Message: "failed writing " + file + ": " + gateMapError(failure.Kind)}
	}
	return "updated " + path + " (" + strconv.Itoa(cat.Repos.Len()) + " repos)", nil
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

func trendingResults(h *Host, opts TrendingOptions, search bool, today string) {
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
	count := len(entries)
	if opts.JSON {
		items := jsonx.Encode(entries)
		updated := jsonx.Encode(cat.Updated)
		var tail string
		if search {
			tail = "\"query\":" + jsonx.Encode(opts.Terms) + ",\"results\":" + items
		} else {
			tail = "\"repos\":" + items
		}
		rulesPrint(h, prettyJSON("{\"count\":"+strconv.Itoa(count)+","+tail+",\"updated\":"+updated+"}"))
		return
	}
	if search {
		path := nativeJoin(opts.Dir, "README.md")
		stamp := rt.Or(cat.Updated, "embedded")
		rulesPrint(h, "catalog updated "+stamp+" ("+path+"); "+strconv.Itoa(count)+" matches for "+strings.Join(opts.Terms, " "))
	}
	for _, row := range entries {
		rulesPrint(h, trendingLine(row, nil)+" · ["+trendingCategory(row)+"]")
	}
}

func trendingCLI(h *Host, args []string) (byte, error) {
	sub, ok := rt.At(args, 0)
	if !ok {
		sub = "help"
	}
	if ciIn([]string{"help", "--help", "-h"}, sub) {
		rulesPrint(h, strings.Join([]string{"Usage:", "dmb trending list [--out DIR] [--limit 20] [--json]", "dmb trending search|find <terms...> [--out DIR] [--limit 20] [--no-refresh] [--json]", "dmb trending expand <repo|terms...> [--prompt TEXT] [--out DIR] [--limit 5] [--offline] [--json]", "dmb trending update [--out DIR] [--topics t1,t2] [--orgs o1,o2] [--limit 10] [--api-base URL] [--offline]", "dmb trending org <orgs...> [--limit 25] [--permissive-only] [--json]"}, "\n"))
		return 0, nil
	}
	rest := slices.Clone(args[1:len(args)])
	today := repoToday(h)
	if sub == "expand" {
		v, err := trendingExpand(h, rest, today)
		if err != nil {
			return 0, err
		}
		return v, nil
	}
	if !ciIn([]string{"list", "find", "search", "update", "org"}, sub) {
		return trendingNetCLI(h, args), nil
	}
	opts := trendingOptions(h, sub, rest)
	if sub == "update" {
		status, err := trendingUpdate(h, opts, today)
		if err != nil {
			failure := err.(UsageError)
			h.Stdio.Eprintln("trending update: " + failure.Message)
			return 1, nil
		}
		rulesPrint(h, status)
	} else if sub == "org" {
		rulesPrint(h, trendingShow(trendingFetch(h, opts.Req), len(opts.Req.Orgs), opts.JSON))
	} else {
		if sub != "list" && len(opts.Terms) == 0 {
			h.Stdio.Eprintln("trending " + sub + ": provide at least one search term")
			return 2, nil
		}
		trendingResults(h, opts, sub != "list", today)
	}
	return 0, nil
}
