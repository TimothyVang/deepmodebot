package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_TrendingCatalogMerge_TrendingDuplicateReferenceKeysUseTheLastValueAndCountOnce(t *testing.T) {
	cat := Catalog{}
	raw := `{"repos":{"a/b":{"caution":"first"},"a/b":{"caution":"last"}}}`
	v, err := trendingReferenceText(&cat, "2026-12-27", raw)
	if err != nil {
		t.Fatal(err)
	}
	if v != 1 {
		t.Fatal("assert failed: v != 1")
	}
	v2, ok := cat.Repos.GetClone("a/b")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if v2.Reference == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if v2.Reference.Caution != "last" {
		t.Fatal("assert failed: v2.Reference.Caution != \"last\"")
	}
}

func Test_TrendingCatalogMerge_TrendingReferencesKeepMetadataSeparateFromTheFirstLiveObservation(t *testing.T) {
	cat := Catalog{}
	raw := `{"reviewed":"2026-02-01","archive":"snapshot","repos":{"A/Old":{"github_id":12,"topics":["cli"],"sources":["src"],"caution":"experimental"}}}`
	v, err := trendingReferenceText(&cat, "2026-02-02", raw)
	if err != nil {
		t.Fatal(err)
	}
	if v != 1 {
		t.Fatal("assert failed: v != 1")
	}
	if !rt.Equal(cat.ReferenceRevision, new(trendingReferenceRevision(raw))) {
		t.Fatal("assert failed: !rt.Equal(cat.ReferenceRevision, new(trendingReferenceRevision(raw)))")
	}
	v2, ok := cat.Repos.GetClone("A/Old")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if trendingObserved(v2) {
		t.Fatal("assert failed: trendingObserved(v2)")
	}
	item, err := jsonx.Parse(`{"full_name":"A/New","id":12,"topic":"dev","stargazers_count":18,"description":"  demo  ","created_at":"2025-01-02T00:00:00Z"}`)
	if err != nil {
		t.Fatal(err)
	}
	trendingMergeItems(&cat, []jsonx.Value{item}, "2026-02-20")
	row, ok2 := cat.Repos.GetClone("A/New")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if !(cat.Repos.Len() == 1 && rt.Equal(cat.Updated, new("2026-02-20"))) {
		t.Fatal("assert failed: !(cat.Repos.Len() == 1 && rt.Equal(cat.Updated, new(\"2026-02-20\")))")
	}
	if !(row.FirstSeen == "2026-02-20" && row.StarsFirstSeen == 18) {
		t.Fatal("assert failed: !(row.FirstSeen == \"2026-02-20\" && row.StarsFirstSeen == 18)")
	}
	if !(row.URL == "https://github.com/A/New" && row.Description == "demo") {
		t.Fatal("assert failed: !(row.URL == \"https://github.com/A/New\" && row.Description == \"demo\")")
	}
	if !(row.Created == "2025-01-02" && row.Pushed == "") {
		t.Fatal("assert failed: !(row.Created == \"2025-01-02\" && row.Pushed == \"\")")
	}
	if !rt.Equal(row.SeenIn, []string{"reference-library", "github-search:dev"}) {
		t.Fatal("assert failed: !rt.Equal(row.SeenIn, []string{\"reference-library\", \"github-search:dev\"})")
	}
	if row.Reference == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if !(row.Reference.Reviewed == "2026-02-01" && rt.Equal(row.Reference.Sources, []string{"src"}) && row.Reference.Archive == "snapshot") {
		t.Fatal("assert failed: !(row.Reference.Reviewed == \"2026-02-01\" && rt.Equal(row.Reference.Sources, []string{\"src\"}) && row.Reference.Archive == \"snapshot\")")
	}
}

func Test_TrendingCatalogMerge_TrendingSimultaneousRenamesRetainHistoriesEvenWhenTwoRepositoriesSwapNames(t *testing.T) {
	cat := Catalog{}
	cat.Repos.Insert("a", CatalogEntry{Name: "a", URL: "a", GithubID: new(1), StarsFirstSeen: 11})
	cat.Repos.Insert("b", CatalogEntry{Name: "b", URL: "b", GithubID: new(2), StarsFirstSeen: 22})
	items, err := jsonx.Decode[[]jsonx.Value](`[{"full_name":"b","id":1},{"full_name":"a","id":2},{"full_name":"c","stargazers_count":33}]`)
	if err != nil {
		t.Fatal(err)
	}
	trendingMergeItems(&cat, items, "2026-02-20")
	v, ok := cat.Repos.GetClone("a")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if v.StarsFirstSeen != 22 {
		t.Fatal("assert failed: v.StarsFirstSeen != 22")
	}
	v2, ok2 := cat.Repos.GetClone("b")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if v2.StarsFirstSeen != 11 {
		t.Fatal("assert failed: v2.StarsFirstSeen != 11")
	}
	c, ok3 := cat.Repos.GetClone("c")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if !(c.StarsFirstSeen == 33 && c.Pushed == "2026-02-20") {
		t.Fatal("assert failed: !(c.StarsFirstSeen == 33 && c.Pushed == \"2026-02-20\")")
	}
}
