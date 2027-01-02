package dmb

import (
	"encoding/hex"
	"slices"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func trendingReferenceRevision(raw string) string {
	return hex.EncodeToString(rt.SHA256([]byte(raw)))
}

func trendingMatchingKey(repos rt.Map[string, CatalogEntry], name string, id *int) string {
	var byName *string
	var byID *string
	lower := rt.AsciiLower(name)
	for _, key := range slices.Clone(repos.Keys()) {
		if id != nil {
			if found := repos.Lookup(key); found != nil && rt.Equal(found.GithubID, id) && key <= rt.Or(byID, key) {
				byID = new(key)
			}
		}
		if rt.AsciiLower(key) == lower && key <= rt.Or(byName, key) {
			byName = new(key)
		}
	}
	found := byID
	if found == nil {
		found = new(rt.Or(byName, name))
	}
	return *found
}

func trendingReference(cat *Catalog, name string, info ReferenceInfo, today string) {
	key := trendingMatchingKey(cat.Repos, name, info.GithubID)
	found := cat.Repos.Remove(key)
	if found == nil {
		found = new(CatalogEntry{
			Name:      name,
			URL:       "https://github.com/" + name,
			GithubID:  info.GithubID,
			Topics:    slices.Clone(info.Topics),
			FirstSeen: today,
			LastSeen:  today,
			SeenIn:    []string{"reference-library"},
		})
	}
	row := *found
	if row.GithubID == nil || rt.Equal(row.GithubID, info.GithubID) {
		row.GithubID = info.GithubID
		row.Reference = new(rt.Clone(info))
		if !(len(row.SeenIn) == 0) && !slices.Contains(row.SeenIn, "reference-library") {
			row.SeenIn = append(row.SeenIn, "reference-library")
		}
	}
	cat.Repos.Insert(key, row)
}

func trendingReferenceText(cat *Catalog, today, raw string) (int, error) {
	doc, err := jsonx.Parse(raw)
	if err != nil {
		bad := err.(jsonx.Bad)
		return 0, UsageError{Message: "invalid embedded repo-references.json: " + guardJSONError(raw, bad)}
	}
	reviewed := boardDisplay(doc, "reviewed", "")
	archive := boardDisplay(doc, "archive", "")
	v, _ := doc.Get("repos")
	repos := decisionFields(v)
	keys := slices.Clone(repos.Keys())
	rt.Sort(keys)
	for _, name := range keys {
		row, _ := repos.Get(name)
		v2, _ := row.Get("github_id")
		info := ReferenceInfo{
			GithubID: v2.AsInt(),
			Reviewed: boardDisplay(row, "reviewed", reviewed),
			Archive:  boardDisplay(row, "archive", archive),
			Topics:   visualStrings(row, "topics"),
			Sources:  visualStrings(row, "sources"),
			Caution:  boardDisplay(row, "caution", ""),
		}
		trendingReference(cat, name, info, today)
	}
	cat.ReferenceRevision = new(trendingReferenceRevision(raw))
	return len(keys), nil
}

func trendingMergeReferences(h *Host, cat *Catalog, today string) (int, error) {
	v, err := trendingReferences(h)
	if err != nil {
		return 0, err
	}
	v2, err := trendingReferenceText(cat, today, v)
	if err != nil {
		return 0, err
	}
	return v2, nil
}

func trendingTimestamp(text string) string {
	if len(text) < 10 || !rt.CharBoundary(text, 10) {
		return ""
	}
	return text[:10]
}

func trendingObservation(item jsonx.Value, today string) CatalogEntry {
	name := boardDisplay(item, "full_name", "")
	url := boardDisplay(item, "html_url", "")
	language := boardDisplay(item, "language", "")
	topic := boardDisplay(item, "topic", "")
	v, _ := item.Get("stargazers_count")
	stars := rt.Or(v.AsInt64(), 0)
	foundBy := boardDisplay(item, "found_by", topic)
	var label string
	if foundBy == "" {
		label = "github-search"
	} else {
		label = "github-search:" + foundBy
	}
	var v2 string
	if url == "" {
		v2 = "https://github.com/" + name
	} else {
		v2 = url
	}
	v3, _ := item.Get("id")
	entry := CatalogEntry{
		Name:           name,
		URL:            v2,
		GithubID:       v3.AsInt(),
		Description:    rt.Trim(firstChars(rt.Trim(boardDisplay(item, "description", "")), 220)),
		Stars:          stars,
		Created:        trendingTimestamp(boardDisplay(item, "created_at", "")),
		Pushed:         trendingTimestamp(boardDisplay(item, "pushed_at", "")),
		FirstSeen:      today,
		StarsFirstSeen: stars,
		LastSeen:       today,
		SeenIn:         []string{label},
	}
	if !(language == "") {
		entry.Language = new(language)
	}
	if !(topic == "") {
		entry.Topics = append(entry.Topics, topic)
	}
	trendingUnion(&entry.Topics, visualStrings(item, "topics"))
	return entry
}

func trendingUpdateEntry(row *CatalogEntry, fresh CatalogEntry) {
	if rt.AsciiLower(row.Name) != rt.AsciiLower(fresh.Name) {
		row.Name = fresh.Name
		row.URL = "https://github.com/" + fresh.Name
	}
	if row.GithubID == nil {
		row.GithubID = fresh.GithubID
	}
	row.Created = trendingEarlier(row.Created, fresh.Created)
	if fresh.Pushed > row.Pushed {
		row.Pushed = fresh.Pushed
	}
	if !trendingObserved(*row) {
		row.FirstSeen = fresh.FirstSeen
		row.StarsFirstSeen = fresh.Stars
	}
	row.Stars = fresh.Stars
	if !(fresh.Description == "") {
		row.Description = fresh.Description
	}
	if fresh.Language != nil {
		row.Language = fresh.Language
	}
	row.LastSeen = fresh.LastSeen
	trendingUnion(&row.SeenIn, fresh.SeenIn)
}

// Detach all incoming identities first so a rename can claim a name that
// another incoming repository has just vacated without losing either history.
func trendingHistory(cat *Catalog, items []jsonx.Value) rt.Map[int, CatalogEntry] {
	var incoming rt.Set[int]
	for _, item := range items {
		v, _ := item.Get("id")
		if found := v.AsInt(); found != nil {
			incoming.Insert(*found)
		}
	}
	var history rt.Map[int, CatalogEntry]
	keys := slices.Clone(cat.Repos.Keys())
	rt.Sort(keys)
	for _, key := range keys {
		found := cat.Repos.Lookup(key)
		if found == nil {
			continue
		}
		if found.GithubID == nil {
			continue
		}
		if incoming.Has(*found.GithubID) {
			found2 := cat.Repos.Remove(key)
			if found2 == nil {
				continue
			}
			history.Insert(*found.GithubID, *found2)
		}
	}
	return history
}

func trendingMergeItems(cat *Catalog, items []jsonx.Value, today string) {
	history := trendingHistory(cat, items)
	for _, item := range items {
		fresh := trendingObservation(item, today)
		key := trendingMatchingKey(cat.Repos, fresh.Name, fresh.GithubID)
		var prior *CatalogEntry
		if found := cat.Repos.Remove(key); found != nil && (found.GithubID == nil || fresh.GithubID == nil || rt.Equal(found.GithubID, fresh.GithubID)) {
			prior = new(*found)
		}
		if fresh.GithubID != nil {
			if found2 := history.Remove(*fresh.GithubID); found2 != nil {
				prior = new(*found2)
			}
		}
		if prior != nil {
			row := rt.Clone(*prior)
			trendingUpdateEntry(&row, fresh)
			cat.Repos.Insert(row.Name, row)
		} else {
			if fresh.Pushed == "" {
				fresh.Pushed = today
			}
			cat.Repos.Insert(fresh.Name, fresh)
		}
	}
	cat.Updated = new(today)
}
