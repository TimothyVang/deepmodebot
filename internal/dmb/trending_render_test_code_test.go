package dmb

import (
	"strings"
	"testing"
)

func Test_TrendingRenderTest_CatalogCategoryPrecedenceAndBoundariesIncludeReferenceTopicsButExcludeCaution(t *testing.T) {
	row := CatalogEntry{Name: "team/skillful", URL: "", Description: "fragile software"}
	if trendingCategory(row) != "Everything else" {
		t.Fatal("assert failed: trendingCategory(row) != \"Everything else\"")
	}
	row.Reference = new(ReferenceInfo{Reviewed: "2026-02-01", Topics: []string{"MCP-client"}, Caution: "prompt"})
	if trendingCategory(row) != "MCP servers and clients" {
		t.Fatal("assert failed: trendingCategory(row) != \"MCP servers and clients\"")
	}
	row.Topics = []string{"AGENTS.md"}
	if trendingCategory(row) != "Agent skills, prompts and rules" {
		t.Fatal("assert failed: trendingCategory(row) != \"Agent skills, prompts and rules\"")
	}
}

func Test_TrendingRenderTest_CatalogLabelsUseReferenceOnlyActivityAndByteLimitedCautionWrapping(t *testing.T) {
	row := CatalogEntry{
		Name:      "a/b",
		URL:       "url",
		Stars:     1250,
		Archived:  true,
		Fork:      true,
		SeenIn:    []string{"reference-library"},
		Reference: new(ReferenceInfo{Reviewed: "2026-02-01", Topics: []string{"a", "b"}, Caution: "  hello \n world "}),
	}
	head := "- [a/b](url) · ★1.2k · ? · license not detected · reference only · reference only: archived, fork · reference 2026-02-01: a, b"
	full := head + " · caution: hello world"
	if trendingLine(row, nil) != full {
		t.Fatal("assert failed: trendingLine(row, nil) != full")
	}
	if trendingLine(row, new(len(full))) != full {
		t.Fatal("assert failed: trendingLine(row, new(len(full))) != full")
	}
	if trendingLine(row, new(len(full)-1)) != head+"\n  caution: hello world" {
		t.Fatal("assert failed: trendingLine(row, new(len(full) - 1)) != head + \"\\n  caution: hello world\"")
	}
	row.SeenIn = []string{"reference-library", "feed"}
	row.StarsFirstSeen = 990
	if !strings.Contains(trendingLine(row, nil), "★1.2k (+260 since seen)") {
		t.Fatal("assert failed: !strings.Contains(trendingLine(row, nil), \"★1.2k (+260 since seen)\")")
	}
}

func Test_TrendingRenderTest_CatalogSearchRanksTokenCoverageBeforeScoreStarsAndName(t *testing.T) {
	cat := Catalog{}
	cat.Repos.Insert("z", CatalogEntry{Name: "z", URL: "", Description: "beta then alpha", Stars: 9})
	cat.Repos.Insert("a", CatalogEntry{Name: "a", URL: "", Description: "beta then alpha", Stars: 9})
	cat.Repos.Insert("alpha", CatalogEntry{Name: "alpha", URL: "", Topics: []string{"alpha"}, Stars: 100})
	cat.Repos.Insert("r", CatalogEntry{Name: "r", URL: "", Reference: new(ReferenceInfo{Reviewed: "2026-01-01", Topics: []string{"alpha"}, Caution: "Beta"})})
	results := trendingSearch(cat, []string{"ALPHA beta"}, 3)
	if len(results) != 3 {
		t.Fatal("assert failed: len(results) != 3")
	}
	if !(results[0].Name == "r" && results[1].Name == "a" && results[2].Name == "z") {
		t.Fatal("assert failed: !(results[0].Name == \"r\" && results[1].Name == \"a\" && results[2].Name == \"z\")")
	}
	if len(trendingSearch(cat, []string{}, 10)) != 0 {
		t.Fatal("assert failed: len(trendingSearch(cat, []string{}, 10)) != 0")
	}
	if len(trendingSearch(cat, []string{"alpha"}, 0)) != 0 {
		t.Fatal("assert failed: len(trendingSearch(cat, []string{\"alpha\"}, 0)) != 0")
	}
}

func Test_TrendingRenderTest_CatalogREADMESortsSourcesAndAppliesInclusiveCreationAndObservationCutoffsIndependently(t *testing.T) {
	cat := Catalog{}
	cat.Sources.Insert("z", "late")
	cat.Sources.Insert("a", "early")
	cat.Repos.Insert("new", CatalogEntry{Name: "new", URL: "", Created: "2026-01-02", SeenIn: []string{"reference-library"}, LastSeen: "2026-02-01"})
	cat.Repos.Insert("old", CatalogEntry{Name: "old", URL: "", Created: "2026-01-01", LastSeen: "2026-01-02"})
	cat.Repos.Insert("past", CatalogEntry{Name: "past", URL: "", LastSeen: "2026-01-01"})
	md := trendingReadme(cat, "2026-02-01")
	if !strings.Contains(md, "Sources this run: a early; z late.") {
		t.Fatal("assert failed: !strings.Contains(md, \"Sources this run: a early; z late.\")")
	}
	if !strings.Contains(md, "## Created in the last 30 days\n\n- [new]()") {
		t.Fatal("assert failed: !strings.Contains(md, \"## Created in the last 30 days\\n\\n- [new]()\")")
	}
	if !strings.Contains(md, `## Everything else

Top 1 of 1 by stars, observed from these sources in the last 30 days.

- [old]()`) {
		t.Fatal("assert failed: !strings.Contains(md, `## Everything else\n\nTop 1 of 1 by stars, observed from these sources in the last 30 days.\n\n- [old]()`)")
	}
	if strings.Contains(md, "[past]()") {
		t.Fatal("assert failed: strings.Contains(md, \"[past]()\")")
	}
	if !strings.HasSuffix(md, "\n") {
		t.Fatal("assert failed: !strings.HasSuffix(md, \"\\n\")")
	}
}
