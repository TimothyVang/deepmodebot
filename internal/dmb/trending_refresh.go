package dmb

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func trendingDiscovery(req TrendingRequest, today string) TrendingRequest {
	const ai = "claude OR mcp OR agent OR llm OR skills is:public created:>="
	req.Queries = []TrendingQuery{
		{"new-this-week", ai + repoShiftDate(today, -7) + " stars:>=30"},
		{"new-this-month", ai + repoShiftDate(today, -30) + " stars:>=200"},
	}
	return req
}

func trendingStale(cat Catalog, today, revision string) bool {
	return rt.Or(cat.Updated, "") <= repoShiftDate(today, -1) || cat.ReferenceRevision == nil || *cat.ReferenceRevision != revision
}

func trendingAdoptable(local, published Catalog, today, revision string) bool {
	if published.Repos.Len() == 0 {
		return false
	}
	if published.ReferenceRevision == nil || *published.ReferenceRevision != revision {
		return local.Repos.Len() == 0
	}
	theirs, ours := rt.Or(published.Updated, ""), rt.Or(local.Updated, "")
	return theirs > ours || theirs == ours && !trendingStale(published, today, revision)
}

func trendingPublished(h *Host, file string) (string, error) {
	repo := boardDisplay(ghbBrand(h), "repo", "")
	if !strings.Contains(repo, "/") {
		return "", UsageError{Message: "the brand names no repository"}
	}
	status, text, err := netGet(h, "https://raw.githubusercontent.com/"+repo+"/main/trending/"+file, 16<<20, 15000)
	if err == nil && status != 200 {
		err = UsageError{Message: "published " + file + " returned HTTP " + strconv.Itoa(int(status))}
	}
	return text, err
}

func trendingCacheDir(h *Host) string {
	var root string
	if install := installGitRoot(h); install != nil {
		root = *install
	} else {
		root = wsReal(h, ".")
	}
	dir, err := scratchDir(h, root)
	if err != nil {
		dir = nativeJoin(root, ".scratch")
	}
	return nativeJoin(dir, "trending")
}

func trendingRefresh(h *Host, opts TrendingOptions, today string) string {
	refs, _ := trendingReferences(h)
	revision := trendingReferenceRevision(refs)
	local := trendingLoadCatalog(h, nativeJoin(opts.Dir, "catalog.json"))
	if !trendingStale(local, today, revision) {
		return opts.Dir
	}
	dir := opts.Dir
	if !opts.Fixed {
		dir = trendingCacheDir(h)
		if dir != opts.Dir {
			cached := trendingLoadCatalog(h, nativeJoin(dir, "catalog.json"))
			if !trendingStale(cached, today, revision) {
				return dir
			}
			if cached.Repos.Len() != 0 && rt.Or(cached.Updated, "") >= rt.Or(local.Updated, "") {
				local = cached
			} else if err := trendingSave(h, dir, local, today); err != nil {
				h.Stdio.Eprintln("warning: refresh failed (" + trendingError(err) + "); searching the stale catalog")
				return opts.Dir
			}
		}
	}
	if text, err := trendingPublished(h, "catalog.json"); err != nil {
		h.Stdio.Eprintln("warning: could not read the published catalog (" + trendingError(err) + ")")
	} else if published := trendingParseCatalog(text); trendingAdoptable(local, published, today, revision) {
		if err := trendingSave(h, dir, published, today); err != nil {
			h.Stdio.Eprintln("warning: " + trendingError(err))
		} else if !trendingStale(published, today, revision) {
			return dir
		} else {
			local = published
		}
	}
	h.Stdio.Eprintln("catalog last updated " + rt.Or(local.Updated, "never") + "; rebuilding it")
	update := TrendingOptions{Dir: dir, Req: TrendingRequest{Base: trendingAPI, Topics: trendingCsv(trendingTopics), Limit: 10}}
	if _, err := trendingUpdate(h, update, today); err != nil {
		h.Stdio.Eprintln("warning: refresh failed (" + trendingError(err) + "); searching the stale catalog")
	}
	return dir
}

func trendingLookup(h *Host, sub string, opts TrendingOptions, today string) byte {
	if sub == "docs" {
		return trendingDocs(h, opts, today)
	}
	if len(opts.Terms) == 0 {
		h.Stdio.Eprintln("trending " + sub + ": provide at least one search term")
		return 2
	}
	dir := opts.Dir
	if !opts.Fixed {
		dir = trendingCacheDir(h)
	}
	path := nativeJoin(dir, "docs.json")
	state := docLoad(h, path)
	if !opts.NoRefresh {
		opts.Dir = trendingRefresh(h, opts, today)
		fresh, err := docUpdate(h, dir, today, state)
		if err == nil {
			state = fresh
		} else {
			h.Stdio.Eprintln("warning: documentation check failed (" + trendingError(err) + ")")
			state = docLoad(h, path)
		}
	}
	trendingResults(h, opts, docSearch(state, opts.Terms, 8, nil), true, today)
	return 0
}

func trendingError(err error) string {
	if failure, ok := err.(UsageError); ok {
		return failure.Message
	}
	return err.Error()
}
