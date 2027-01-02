package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_TrendingCatalog_TrendingDuplicateInputKeysRetainObservationOrderAndTheEarliestBaseline(t *testing.T) {
	earlier := `"same":{"name":"Acme/Probe","url":"first","github_id":77,"stars":31,"stars_first_seen":12,"first_seen":"2026-11-01","created":"2024-01-01","last_seen":"2026-12-19"}`
	latest := `"same":{"name":"acme/probe","url":"last","stars":0,"last_seen":"2026-12-19"}`
	library := `"lib":{"name":"ACME/PROBE","url":"ref","github_id":77,"stars":99,"seen_in":["reference-library"],"last_seen":"2026-12-21"}`
	for _, data := range []string{earlier + "," + latest + "," + library, library + "," + earlier + "," + latest, earlier + "," + library + "," + latest} {
		cat := trendingParseCatalog("{\"repos\":{" + data + "}}")
		if cat.Repos.Len() != 1 {
			t.Fatal("assert failed: cat.Repos.Len() != 1")
		}
		row, ok := cat.Repos.GetClone("acme/probe")
		if !ok {
			t.Fatal(rt.NotFound{})
		}
		if !(rt.Equal(row.GithubID, new(77)) && row.Stars == 0 && row.StarsFirstSeen == 12) {
			t.Fatal("assert failed: !(rt.Equal(row.GithubID, new(77)) && row.Stars == 0 && row.StarsFirstSeen == 12)")
		}
		if !(row.FirstSeen == "2026-11-01" && row.Created == "2024-01-01" && row.URL == "last") {
			t.Fatal("assert failed: !(row.FirstSeen == \"2026-11-01\" && row.Created == \"2024-01-01\" && row.URL == \"last\")")
		}
		if !trendingObserved(row) {
			t.Fatal("assert failed: !trendingObserved(row)")
		}
	}
	reverse := trendingParseCatalog("{\"repos\":{" + latest + "," + library + "," + earlier + "}}")
	v, ok := reverse.Repos.GetClone("Acme/Probe")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if v.Stars != 31 {
		t.Fatal("assert failed: v.Stars != 31")
	}
}

func Test_TrendingCatalog_TrendingAmbiguousAliasesNeverTransferHistoryBetweenUnrelatedIDs(t *testing.T) {
	old := CatalogEntry{Name: "x/old", URL: "old", GithubID: new(7), StarsFirstSeen: 9, LastSeen: "2026-01-01"}
	renamed := CatalogEntry{Name: "x/new", URL: "new", GithubID: new(7), LastSeen: "2026-01-02"}
	reused := CatalogEntry{Name: "X/old", URL: "other", GithubID: new(8), Stars: 3, LastSeen: "2026-01-03"}
	latest := CatalogEntry{Name: "X/OLD", URL: "latest", LastSeen: "2026-01-04"}
	known := trendingRows([]CatalogEntry{rt.Clone(old), rt.Clone(renamed), rt.Clone(latest)})
	if known.Len() != 1 {
		t.Fatal("assert failed: known.Len() != 1")
	}
	v, ok := known.GetClone("X/OLD")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v.GithubID, new(7)) {
		t.Fatal("assert failed: !rt.Equal(v.GithubID, new(7))")
	}
	ambiguous := trendingRows([]CatalogEntry{old, renamed, reused, latest})
	if ambiguous.Len() != 2 {
		t.Fatal("assert failed: ambiguous.Len() != 2")
	}
	v2, ok2 := ambiguous.GetClone("x/new")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if v2.StarsFirstSeen != 9 {
		t.Fatal("assert failed: v2.StarsFirstSeen != 9")
	}
	v3, ok3 := ambiguous.GetClone("X/old")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v3.GithubID, new(8)) {
		t.Fatal("assert failed: !rt.Equal(v3.GithubID, new(8))")
	}
}

func Test_TrendingCatalog_TrendingInvalidatesConflictingReferenceIDsAndSkipsEmptyOptionalFields(t *testing.T) {
	cat := trendingParseCatalog(`{"reference_revision":"old","repos":{"entry":{"name":"x","url":"u","github_id":7,"reference":{"github_id":8,"reviewed":"","topics":[],"caution":""}}}}`)
	if cat.ReferenceRevision != nil {
		t.Fatal("assert failed: cat.ReferenceRevision != nil")
	}
	v, ok := cat.Repos.GetClone("x")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if v.Reference != nil {
		t.Fatal("assert failed: v.Reference != nil")
	}
	encoded := jsonx.Encode(cat)
	if !(!strings.Contains(encoded, "\"reference\"") && !strings.Contains(encoded, "reference_revision")) {
		t.Fatal("assert failed: !(!strings.Contains(encoded, \"\\\"reference\\\"\") && !strings.Contains(encoded, \"reference_revision\"))")
	}
	if !strings.Contains(encoded, "\"language\":null") {
		t.Fatal("assert failed: !strings.Contains(encoded, \"\\\"language\\\":null\")")
	}
	if trendingParseCatalog(`{"repos":{"entry":{"url":"u"}}}`).Repos.Len() != 0 {
		t.Fatal("assert failed: trendingParseCatalog(`{\"repos\":{\"entry\":{\"url\":\"u\"}}}`).Repos.Len() != 0")
	}
}
