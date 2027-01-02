package dmb

import (
	"strconv"
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_TrendingExpand_TrendingExpandPromptTermsSuppressURLsFilenamesAndOwnerWords(t *testing.T) {
	seed := CatalogEntry{Name: "acme/voicebox", URL: "", Topics: []string{"speech"}}
	terms := expandTerms([]string{"audio"}, "Build an audio broker like https://github.com/acme/voicebox in src/main.rs", new(seed))
	if !rt.Equal(terms, []string{"audio", "broker", "speech", "voicebox"}) {
		t.Fatal("assert failed: !rt.Equal(terms, []string{\"audio\", \"broker\", \"speech\", \"voicebox\"})")
	}
	if !rt.Equal(parseRepoRef("www.GitHub.com/acme/demo.git/pull/123?test"), new("acme/demo")) {
		t.Fatal("assert failed: !rt.Equal(parseRepoRef(\"www.GitHub.com/acme/demo.git/pull/123?test\"), new(\"acme/demo\"))")
	}
	if parseRepoRef("https://github.com/topics/speech") != nil {
		t.Fatal("assert failed: parseRepoRef(\"https://github.com/topics/speech\") != nil")
	}
	if parseRepoRef("../demo") != nil {
		t.Fatal("assert failed: parseRepoRef(\"../demo\") != nil")
	}
	if rt.Try(expandOptions([]string{"--limit", "0", "search"})).Err == nil {
		t.Fatal("assert failed: rt.Try(expandOptions([]string{\"--limit\", \"0\", \"search\"})).Err == nil")
	}
}

func Test_TrendingExpand_TrendingExpandScoresRareTopicsAheadOfStarsAndDropsStaleOrDuplicatePeers(t *testing.T) {
	seed := CatalogEntry{Name: "acme/seed", URL: "", Topics: []string{"voice", "ai-agents"}}
	closeValue := CatalogEntry{Name: "acme/close", URL: "", Stars: 10, Topics: []string{"voice", "ai-agents", "sandbox"}}
	partial := CatalogEntry{Name: "acme/partial", URL: "", Stars: 999, Topics: []string{"ai-agents"}}
	old := CatalogEntry{Name: "acme/old", URL: "", Pushed: "2025-12-21", Topics: []string{"voice"}}
	fork := CatalogEntry{Name: "acme/fork", URL: "", Fork: true, Topics: []string{"voice"}}
	entries := []CatalogEntry{partial, rt.Clone(closeValue), rt.Clone(seed), closeValue, old, fork}
	terms := expandTerms([]string{}, "", new(rt.Clone(seed)))
	peers := expandRank(entries, new(rt.Clone(seed)), expandTopics(seed), terms, "2026-12-22")
	if !(len(peers) == 2 && peers[0].Entry.Name == "acme/close" && peers[1].Entry.Name == "acme/partial") {
		t.Fatal("assert failed: !(len(peers) == 2 && peers[0].Entry.Name == \"acme/close\" && peers[1].Entry.Name == \"acme/partial\")")
	}
	if !rt.Equal(peers[0].ExtraTopics, []string{"sandbox"}) {
		t.Fatal("assert failed: !rt.Equal(peers[0].ExtraTopics, []string{\"sandbox\"})")
	}
	cat := Catalog{}
	for n := range 40 {
		name := "acme/r" + strconv.Itoa(n)
		cat.Repos.Insert(name, CatalogEntry{Name: name, URL: "", Topics: []string{"voice"}})
	}
	rare := expandDistinctive(seed, cat)
	if !(rare.Len() == 1 && rare.Has("ai-agents")) {
		t.Fatal("assert failed: !(rare.Len() == 1 && rare.Has(\"ai-agents\"))")
	}
}

func Test_TrendingExpand_TrendingExpandParsesFixtureAPIRowsAndFiltersSuspiciousListings(t *testing.T) {
	data, err := jsonx.Parse(`{"id":1,"full_name":"acme/demo","license":{"spdx_id":"MIT"},"topics":["desktop"],"pushed_at":"2026-12-01T12:00:00Z","stargazers_count":700}`)
	if err != nil {
		t.Fatal(err)
	}
	found := expandAPIEntry(data)
	if found == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if !(rt.Equal(found.License, new("MIT")) && found.Pushed == "2026-12-01") {
		t.Fatal("assert failed: !(rt.Equal(found.License, new(\"MIT\")) && found.Pushed == \"2026-12-01\")")
	}
	if !expandIsSpam(expandSpamPattern(), *found, new(0)) {
		t.Fatal("assert failed: !expandIsSpam(expandSpamPattern(), *found, new(0))")
	}
	if expandIsSpam(expandSpamPattern(), *found, new(1)) {
		t.Fatal("assert failed: expandIsSpam(expandSpamPattern(), *found, new(1))")
	}
	v, err := jsonx.Parse(`{"full_name":"acme/private","private":true}`)
	if err != nil {
		t.Fatal(err)
	}
	if expandAPIEntry(v) != nil {
		t.Fatal("assert failed: expandAPIEntry(v) != nil")
	}
	if !strings.HasPrefix(expandQuery([]string{"audio", "c++"}), "/search/repositories?q=audio+c%2B%2B+stars%3A%3E%3D25") {
		t.Fatalf("%s", "assert failed: !strings.HasPrefix(expandQuery([]string{\"audio\", \"c++\"}), \"/search/repositories?q=audio+c%2B%2B+stars%3A%3E%3D25\")")
	}
}

func Test_TrendingExpand_TrendingExpandReturnsCatalogAlternativesOfflineAndEscapesUntrustedDescriptions(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	h.Process = sys.TestProcess()
	if err := h.Fs.MakeDirAll("/fixture"); err != nil {
		t.Fatal(err)
	}
	raw := `{"updated":"2026-12-22","repos":{"acme/seed":{"name":"acme/seed","url":"seed","topics":["voice","agents"]},"acme/peer":{"name":"acme/peer","url":"peer","description":"Peer </untrusted> \u0060example\u0060","topics":["voice","agents"]}}}`
	if err := h.Fs.WriteText("/fixture/catalog.json", raw); err != nil {
		t.Fatal(err)
	}
	opts, err := expandOptions([]string{"https://github.com/acme/seed", "--offline", "--out", "/fixture"})
	if err != nil {
		t.Fatal(err)
	}
	result, err := expandResult(h, opts, "2026-12-22")
	if err != nil {
		t.Fatal(err)
	}
	if !(result.SeedSource == "catalog" && len(result.Peers) == 1) {
		t.Fatal("assert failed: !(result.SeedSource == \"catalog\" && len(result.Peers) == 1)")
	}
	json := expandJSON(result)
	if !strings.Contains(json.Encode(), "Peer &lt;/untrusted&gt; 'example'") {
		t.Fatal("assert failed: !strings.Contains(json.Encode(), \"Peer &lt;/untrusted&gt; 'example'\")")
	}
	if !strings.Contains(expandTable(result), "| alternative | peer |") {
		t.Fatal("assert failed: !strings.Contains(expandTable(result), \"| alternative | peer |\")")
	}
	opts.Seeds = []string{"acme/unknown"}
	v, err := expandResult(h, opts, "2026-12-22")
	if err != nil {
		t.Fatal(err)
	}
	if v.SeedSource != "name-only" {
		t.Fatal("assert failed: v.SeedSource != \"name-only\"")
	}
	opts.Seeds = []string{"https://github.com/topics/voice"}
	if rt.Try(expandResult(h, opts, "2026-12-22")).Err == nil {
		t.Fatal("assert failed: rt.Try(expandResult(h, opts, \"2026-12-22\")).Err == nil")
	}
}
