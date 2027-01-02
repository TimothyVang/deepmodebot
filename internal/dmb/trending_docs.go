package dmb

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type DocChange struct {
	Date   string `json:"date"`
	Kind   string `json:"kind"`
	Source string `json:"source"`
	URL    string `json:"url"`
	Title  string `json:"title"`
}

type DocState struct {
	Updated *string                      `json:"updated"`
	Errors  map[string]string            `json:"errors"`
	Changes []DocChange                  `json:"changes"`
	Sources map[string]map[string]string `json:"sources"`
}

type DocPage struct{ Title, Stamp string }

type DocSource struct {
	Name   string `json:"name"`
	URL    string `json:"url"`
	Prefix string `json:"prefix"`
	Skill  string `json:"skill"`
}

func docSources(h *Host) ([]DocSource, error) {
	raw, err := packageAsset(h, "native/data/doc-sources.json")
	if err != nil {
		return nil, err
	}
	doc, err := jsonx.Decode[struct {
		Sources []DocSource `json:"sources"`
	}](raw)
	if err != nil {
		return nil, UsageError{Message: "invalid embedded doc-sources.json"}
	}
	return doc.Sources, nil
}

func docHost(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return parsed.Hostname()
}

func docURL(raw string, source DocSource) string {
	address, _, _ := strings.Cut(strings.TrimSpace(raw), "#")
	if strings.HasPrefix(address, "/") && !strings.HasPrefix(address, "//") {
		address = "https://" + docHost(source.URL) + address
	}
	if len(address) > 500 || !strings.HasPrefix(address, "https://") || strings.HasSuffix(address, ".xml") || !strings.HasPrefix(address, source.Prefix) {
		return ""
	}
	for _, r := range address {
		if r <= 32 || strings.ContainsRune("\"<>`\\\x7f", r) {
			return ""
		}
	}
	parsed, err := url.Parse(address)
	if err != nil || parsed.Hostname() == "" || parsed.User != nil {
		return ""
	}
	return address
}

func docPages(text string, source DocSource) map[string]DocPage {
	out := make(map[string]DocPage)
	_, xmlBody, sitemap := strings.Cut(text, "<loc>")
	if sitemap {
		for part := range strings.SplitSeq(xmlBody, "<loc>") {
			address, tail, ok := strings.Cut(part, "</loc>")
			if !ok {
				continue
			}
			if page := docURL(address, source); page != "" {
				_, stamp, _ := strings.Cut(tail, "<lastmod>")
				out[page] = DocPage{Stamp: firstChars(strings.TrimSpace(stamp), 10)}
			}
		}
	} else {
		for line := range strings.SplitSeq(text, "\n") {
			docMarkdownLinks(out, source, line)
		}
	}
	return out
}

func docMarkdownLinks(out map[string]DocPage, source DocSource, rest string) {
	for {
		head, tail, ok := strings.Cut(rest, "](")
		if !ok {
			return
		}
		address, next, ok := strings.Cut(tail, ")")
		at := strings.LastIndexByte(head, '[')
		if !ok || at < 0 {
			return
		}
		rest = next
		if page := docURL(address, source); page != "" {
			title := head[at+1:]
			stamp := sha256.Sum256([]byte(title + "\n" + strings.TrimSpace(rest)))
			out[page] = DocPage{expandQuote(firstChars(title, 120)), hex.EncodeToString(stamp[:4])}
		}
	}
}

func docDiff(state *DocState, name string, pages map[string]DocPage, today string) []DocChange {
	if state.Sources == nil {
		state.Sources = make(map[string]map[string]string)
	}
	old, known := state.Sources[name]
	next := make(map[string]string, len(pages))
	var found, changed []DocChange
	for _, address := range slices.Sorted(maps.Keys(pages)) {
		page := pages[address]
		next[address] = page.Stamp
		if !known {
			continue
		}
		if stamp, exists := old[address]; !exists {
			found = append(found, DocChange{today, "new", name, address, page.Title})
		} else if stamp != page.Stamp {
			changed = append(changed, DocChange{today, "changed", name, address, page.Title})
		}
	}
	if len(changed) < 20 || len(changed)*2 < len(pages) {
		found = append(found, changed...)
	}
	for _, address := range slices.Sorted(maps.Keys(old)) {
		if _, exists := next[address]; !exists {
			found = append(found, DocChange{today, "removed", name, address, ""})
		}
	}
	state.Sources[name] = next
	return found
}

func docLoad(h *Host, path string) DocState {
	raw, _ := h.Fs.ReadText(path)
	var state DocState
	if json.Unmarshal([]byte(raw), &state) != nil {
		return DocState{}
	}
	return state
}

func docSave(h *Host, dir string, state DocState) error {
	body, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	err = h.Fs.MakeDirAll(dir)
	if err == nil {
		err = h.Fs.WriteAtomic(nativeJoin(dir, "docs.json"), append(body, '\n'))
	}
	if err != nil {
		return UsageError{Message: "failed writing docs.json: " + gateMapError(err.(sys.IoError).Kind)}
	}
	return nil
}

func docRefresh(h *Host, state *DocState, sources []DocSource, today string) error {
	hosts := make([]string, 0, len(sources))
	for _, source := range sources {
		if strings.HasPrefix(source.URL, "https://") {
			hosts = append(hosts, docHost(source.URL))
		}
	}
	fetch := func(source DocSource) rt.Result[map[string]DocPage, error] {
		if !strings.HasPrefix(source.URL, "https://") {
			return rt.Try[map[string]DocPage](nil, UsageError{Message: "documentation index must use HTTPS"})
		}
		status, text, err := netGet(h, source.URL, 8<<20, 15000, hosts...)
		if err != nil {
			return rt.Try[map[string]DocPage](nil, err)
		}
		if status != 200 {
			return rt.Try[map[string]DocPage](nil, UsageError{Message: fmt.Sprintf("HTTP %d", status)})
		}
		pages := docPages(text, source)
		if len(pages) == 0 {
			return rt.Try[map[string]DocPage](nil, UsageError{Message: "the index lists no pages"})
		}
		return rt.Result[map[string]DocPage, error]{Value: pages}
	}
	failures := make(map[string]string)
	for start := 0; start < len(sources); start += 8 {
		batch := sources[start:min(start+8, len(sources))]
		for i, result := range rt.ParMap(h.Tasks, batch, fetch) {
			name := batch[i].Name
			if result.Err != nil {
				failures[name] = trendingError(result.Err)
			} else {
				state.Changes = append(state.Changes, docDiff(state, name, result.Value, today)...)
			}
		}
	}
	if len(failures) == len(sources) {
		return UsageError{Message: "no documentation index could be read"}
	}
	cutoff := repoShiftDate(today, -120)
	state.Changes = slices.DeleteFunc(state.Changes, func(row DocChange) bool { return row.Date < cutoff })
	if state.Changes == nil {
		state.Changes = []DocChange{}
	}
	state.Errors = failures
	state.Updated = new(today)
	return nil
}

func docCurrent(state DocState, sources []DocSource, today string) bool {
	if rt.Or(state.Updated, "") < today {
		return false
	}
	for _, source := range sources {
		_, fetched := state.Sources[source.Name]
		_, failed := state.Errors[source.Name]
		if !fetched && !failed {
			return false
		}
	}
	return true
}

func docUpdate(h *Host, dir, today string, state DocState) (DocState, error) {
	sources, err := docSources(h)
	if err != nil || docCurrent(state, sources, today) {
		return state, err
	}
	if len(state.Sources) == 0 {
		if text, err := trendingPublished(h, "docs.json"); err == nil {
			var published DocState
			if json.Unmarshal([]byte(text), &published) == nil && rt.Or(published.Updated, "") > rt.Or(state.Updated, "") {
				if err := docSave(h, dir, published); err != nil {
					return state, err
				}
				state = published
			}
		}
	}
	if !docCurrent(state, sources, today) {
		if err := docRefresh(h, &state, sources, today); err != nil {
			return state, err
		}
		return state, docSave(h, dir, state)
	}
	return state, nil
}

func docHas(text string, terms []string) bool {
	low := rt.AsciiLower(text)
	for _, term := range terms {
		if !strings.Contains(low, term) {
			return false
		}
	}
	return true
}

func docRecentMatches(state DocState, terms []string, limit int, names []string) []DocChange {
	out := []DocChange{}
	for _, row := range slices.Backward(state.Changes) {
		if len(out) >= limit {
			break
		}
		if len(names) != 0 && !ciIn(names, row.Source) || row.Kind == "removed" && len(terms) != 0 {
			continue
		}
		if docHas(row.Source+" "+row.Title+" "+row.URL, terms) {
			out = append(out, row)
		}
	}
	return out
}

func docRankedPages(state DocState, terms, names []string, seen map[string]bool) []DocChange {
	var pages []DocChange
	date := rt.Or(state.Updated, "")
	for name, addresses := range state.Sources {
		if len(names) != 0 && !ciIn(names, name) {
			continue
		}
		for address := range addresses {
			if !seen[address] && docHas(name+" "+address, terms) {
				pages = append(pages, DocChange{date, "page", name, address, ""})
			}
		}
	}
	slices.SortFunc(pages, func(a, b DocChange) int {
		return cmp.Or(cmp.Compare(len(a.URL), len(b.URL)), cmp.Compare(a.URL, b.URL), cmp.Compare(a.Source, b.Source))
	})
	return pages
}

func docSearch(state DocState, terms []string, limit int, names []string) []DocChange {
	terms = slices.Clone(terms)
	for i := range terms {
		terms[i] = rt.AsciiLower(terms[i])
	}
	out := docRecentMatches(state, terms, limit, names)
	if len(terms) == 0 || len(out) >= limit {
		return out
	}
	seen := make(map[string]bool, len(out))
	for _, row := range out {
		seen[row.URL] = true
	}
	for _, page := range docRankedPages(state, terms, names, seen) {
		if len(out) >= limit {
			break
		}
		if !seen[page.URL] {
			seen[page.URL] = true
			out = append(out, page)
		}
	}
	return out
}

func docSkillSources(skill string, sources []DocSource) ([]string, error) {
	var names []string
	skills := make(map[string]bool)
	for _, source := range sources {
		if source.Skill == skill {
			names = append(names, source.Name)
		}
		skills[source.Skill] = true
	}
	if len(names) == 0 {
		return nil, UsageError{Message: fmt.Sprintf("no documentation is tracked for skill '%s'; use one of: %s", skill, strings.Join(slices.Sorted(maps.Keys(skills)), ", "))}
	}
	return names, nil
}

func docLine(row DocChange) string {
	line := "doc " + row.Kind + " " + row.Date + " · " + row.Source
	if row.Title != "" {
		line += " · " + row.Title
	}
	return line + " · " + row.URL
}

func trendingDocs(h *Host, opts TrendingOptions, today string) byte {
	var names []string
	if opts.Skill != "" {
		sources, err := docSources(h)
		if err == nil {
			names, err = docSkillSources(opts.Skill, sources)
		}
		if err != nil {
			h.Stdio.Eprintln("trending docs: " + trendingError(err))
			return 2
		}
	}
	dir := opts.Dir
	if !opts.Fixed {
		dir = trendingCacheDir(h)
	}
	path := nativeJoin(dir, "docs.json")
	state := docLoad(h, path)
	var status byte
	if !opts.NoRefresh {
		fresh, err := docUpdate(h, dir, today, state)
		if err != nil {
			h.Stdio.Eprintln("trending docs: " + trendingError(err))
			status = 1
			state = docLoad(h, path)
		} else {
			state = fresh
		}
	}
	pages := 0
	for _, entries := range state.Sources {
		pages += len(entries)
	}
	for _, name := range slices.Sorted(maps.Keys(state.Errors)) {
		h.Stdio.Eprintln("warning: " + name + ": " + state.Errors[name])
	}
	shown := docSearch(state, opts.Terms, opts.Req.Limit, names)
	if opts.JSON {
		if state.Errors == nil {
			state.Errors = map[string]string{}
		}
		if shown == nil {
			shown = []DocChange{}
		}
		body, err := json.MarshalIndent(map[string]any{"changes": shown, "count": len(state.Changes), "errors": state.Errors, "pages": pages, "sources": len(state.Sources), "updated": state.Updated}, "", "  ")
		if err != nil {
			h.Stdio.Eprintln("trending docs: " + err.Error())
			return 1
		}
		rulesPrint(h, string(body))
	} else {
		rulesPrint(h, fmt.Sprintf("docs checked %s (%s); %d pages in %d sources; %d changes in the last 120 days", rt.Or(state.Updated, "never"), path, pages, len(state.Sources), len(state.Changes)))
		for _, row := range shown {
			rulesPrint(h, docLine(row))
		}
	}
	return status
}
