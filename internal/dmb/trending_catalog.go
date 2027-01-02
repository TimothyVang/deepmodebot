package dmb

import (
	"slices"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type ReferenceInfo struct {
	GithubID *int     `json:"github_id,omitempty"`
	Reviewed string   `json:"reviewed,required"`
	Archive  string   `json:"archive,omitempty"`
	Topics   []string `json:"topics,required"`
	Sources  []string `json:"sources,omitempty"`
	Caution  string   `json:"caution,required"`
}

type CatalogEntry struct {
	Name           string         `json:"name,required"`
	URL            string         `json:"url,required"`
	GithubID       *int           `json:"github_id,omitempty"`
	Description    string         `json:"description"`
	Language       *string        `json:"language"`
	License        *string        `json:"license"`
	Topics         []string       `json:"topics"`
	Stars          int64          `json:"stars"`
	Created        string         `json:"created"`
	Pushed         string         `json:"pushed"`
	FirstSeen      string         `json:"first_seen"`
	StarsFirstSeen int64          `json:"stars_first_seen"`
	LastSeen       string         `json:"last_seen"`
	SeenIn         []string       `json:"seen_in"`
	Archived       bool           `json:"archived"`
	Fork           bool           `json:"fork"`
	Reference      *ReferenceInfo `json:"reference,omitempty"`
}

type Catalog struct {
	Updated           *string                      `json:"updated"`
	Sources           rt.Map[string, string]       `json:"sources"`
	ReferenceRevision *string                      `json:"reference_revision,omitempty"`
	Repos             rt.Map[string, CatalogEntry] `json:"repos"`
}

// Keep incoming object values in their original order. Later rows win ties,
// including repeated JSON keys and observations with differently cased names.
type TrendingDocument struct {
	Updated           *string                `json:"updated"`
	Sources           rt.Map[string, string] `json:"sources"`
	ReferenceRevision *string                `json:"reference_revision"`
	Repos             jsonx.Value            `json:"repos"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *TrendingDocument) SetDefaults() {
	v.Repos = cockpitObject([]rt.Tuple2[string, jsonx.Value]{})
}

func trendingObserved(row CatalogEntry) bool {
	if len(row.SeenIn) == 0 {
		return true
	}
	for _, source := range row.SeenIn {
		if source != "reference-library" {
			return true
		}
	}
	return false
}

func trendingEarlier(left, right string) string {
	if left == "" || !(right == "") && right < left {
		return right
	}
	return left
}

func trendingUnion(dst *[]string, src []string) {
	for _, value := range src {
		if !(value == "") && !slices.Contains(*dst, value) {
			*dst = append(*dst, value)
		}
	}
}

func trendingPrefer(prior, incoming CatalogEntry) bool {
	a := trendingObserved(prior)
	b := trendingObserved(incoming)
	if a != b {
		return b
	}
	return incoming.LastSeen >= prior.LastSeen
}

func trendingDuplicate(dst *CatalogEntry, incoming CatalogEntry) bool {
	observed := trendingObserved(*dst)
	next := trendingObserved(incoming)
	replace := trendingPrefer(*dst, incoming)
	earlier := !(incoming.FirstSeen == "") && (dst.FirstSeen == "" || incoming.FirstSeen < dst.FirstSeen)
	if next && !observed || next == observed && earlier {
		dst.FirstSeen = incoming.FirstSeen
		dst.StarsFirstSeen = incoming.StarsFirstSeen
	}
	var unlabelled bool
	if replace {
		unlabelled = len(incoming.SeenIn) == 0
	} else {
		unlabelled = len(dst.SeenIn) == 0
	}
	if replace {
		dst.Name = incoming.Name
		dst.URL = incoming.URL
		dst.Stars = incoming.Stars
		dst.LastSeen = incoming.LastSeen
	}
	if dst.GithubID == nil {
		dst.GithubID = incoming.GithubID
	}
	if dst.Description == "" || len(rt.Trim(incoming.Description)) > len(rt.Trim(dst.Description)) {
		dst.Description = rt.Trim(incoming.Description)
	} else {
		dst.Description = rt.Trim(dst.Description)
	}
	if dst.Language == nil {
		dst.Language = incoming.Language
	}
	if dst.License == nil {
		dst.License = incoming.License
	}
	dst.Created = trendingEarlier(dst.Created, incoming.Created)
	if incoming.Pushed > dst.Pushed {
		dst.Pushed = incoming.Pushed
	}
	trendingUnion(&dst.Topics, incoming.Topics)
	trendingUnion(&dst.SeenIn, incoming.SeenIn)
	if unlabelled && !trendingObserved(*dst) {
		dst.SeenIn = []string{}
	}
	if dst.Reference == nil {
		dst.Reference = rt.Clone(incoming.Reference)
	}
	return replace
}

func trendingAliases(rows []CatalogEntry) rt.Map[string, *int] {
	var aliases rt.Map[string, *int]
	for _, row := range rows {
		if row.GithubID == nil {
			continue
		}
		key := rt.AsciiLower(row.Name)
		prior, ok := aliases.Get(key)
		if !ok {
			prior = row.GithubID
		}
		var v *int
		if rt.Equal(prior, row.GithubID) {
			v = row.GithubID
		} else {
			v = nil
		}
		aliases.Insert(key, v)
	}
	return aliases
}

func trendingReconcile(rows []CatalogEntry) rt.Map[int, CatalogEntry] {
	aliases := trendingAliases(rows)
	var byID rt.Map[int, int]
	var pending rt.Map[int, CatalogEntry]
	for i := range len(rows) {
		row := rt.Clone(rows[i])
		row.Description = rt.TrimEnd(row.Description)
		if row.GithubID == nil {
			v, _ := aliases.Get(rt.AsciiLower(row.Name))
			row.GithubID = v
		}
		if row.GithubID == nil {
			pending.Insert(i, row)
			continue
		}
		prev, ok := byID.Get(*row.GithubID)
		if !ok {
			prev = i
		}
		if prev == i {
			pending.Insert(i, row)
			byID.Insert(*row.GithubID, i)
			continue
		}
		found := pending.Remove(prev)
		if found == nil {
			continue
		}
		prior := *found
		var index int
		if trendingDuplicate(&prior, row) {
			index = i
		} else {
			index = prev
		}
		byID.Insert(*row.GithubID, index)
		pending.Insert(index, prior)
	}
	return pending
}

func trendingRows(rows []CatalogEntry) rt.Map[string, CatalogEntry] {
	pending := trendingReconcile(rows)
	var names rt.Map[string, CatalogEntry]
	indices := slices.Clone(pending.Keys())
	rt.Sort(indices)
	for _, i := range indices {
		found := pending.Remove(i)
		if found == nil {
			continue
		}
		row := *found
		key := rt.AsciiLower(row.Name)
		found2 := names.Remove(key)
		if found2 == nil {
			names.Insert(key, row)
			continue
		}
		prior := *found2
		if rt.Equal(prior.GithubID, row.GithubID) {
			trendingDuplicate(&prior, row)
		} else if row.GithubID != nil && (prior.GithubID == nil || trendingPrefer(prior, row)) {
			prior = row
		}
		names.Insert(key, prior)
	}
	var repos rt.Map[string, CatalogEntry]
	for _, key := range slices.Clone(names.Keys()) {
		found := names.Remove(key)
		if found == nil {
			continue
		}
		row := *found
		repos.Insert(row.Name, row)
	}
	return repos
}

func trendingValidate(cat *Catalog) {
	for _, key := range slices.Clone(cat.Repos.Keys()) {
		row, ok := cat.Repos.GetClone(key)
		if !ok {
			continue
		}
		if row.Reference == nil {
			continue
		}
		if row.GithubID == nil || row.Reference.GithubID == nil {
			cat.ReferenceRevision = nil
		} else if !rt.Equal(row.GithubID, row.Reference.GithubID) {
			cat.ReferenceRevision = nil
			row.Reference = nil
			cat.Repos.Insert(key, row)
		}
	}
}

func trendingNormalize(cat *Catalog) {
	keys := slices.Clone(cat.Repos.Keys())
	rt.Sort(keys)
	var rows []CatalogEntry
	for _, key := range keys {
		found := cat.Repos.Remove(key)
		if found == nil {
			continue
		}
		rows = append(rows, *found)
	}
	cat.Repos = trendingRows(rows)
	trendingValidate(cat)
}

func trendingParseCatalog(text string) Catalog {
	doc, err := jsonx.Decode[TrendingDocument](text)
	if err != nil {
		return Catalog{}
	}
	if !doc.Repos.IsObject() {
		return Catalog{}
	}
	values := doc.Repos.Items()
	var rows []CatalogEntry
	for i := range len(values) {
		row, err := jsonx.Decode[CatalogEntry](values[i].Encode())
		if err != nil {
			return Catalog{}
		}
		rows = append(rows, row)
	}
	cat := Catalog{Updated: doc.Updated, Sources: doc.Sources, ReferenceRevision: doc.ReferenceRevision, Repos: trendingRows(rows)}
	trendingValidate(&cat)
	return cat
}

func trendingLoadCatalog(h *Host, path string) Catalog {
	text, err := h.Fs.ReadText(path)
	if err != nil {
		return Catalog{}
	}
	return trendingParseCatalog(text)
}
