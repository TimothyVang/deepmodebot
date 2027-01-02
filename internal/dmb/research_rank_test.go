package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
)

func Test_ResearchRank_ResearchRankingFindsALateExactTitleInterleavesComparableResultsAndKeepsRetractionsLast(t *testing.T) {
	hits, err := jsonx.Parse(`[
        {"source":"a","title":"C timers"},
        {"source":"a","title":"C++ timing","summary":"Timers"},
        {"source":"a","title":"C++ timers design"},
        {"source":"a","title":"C++ timers implementation"},
        {"source":"b","title":"More C++ timers"},
        {"source":"b","title":"C++ Timers","doi":"10/bad","retracted":true},
        {"source":"b","title":"C++ timers","doi":"10/ok"}
    ]`)
	if err != nil {
		t.Fatal(err)
	}
	ranked := rhMerge(simShardValues(hits), false, nil, "c++ timers")
	if !(len(ranked) == 7 && boardDisplay(ranked[0], "doi", "") == "10/ok") {
		t.Fatal("assert failed: !(len(ranked) == 7 && boardDisplay(ranked[0], \"doi\", \"\") == \"10/ok\")")
	}
	if boardDisplay(ranked[1], "source", "") == boardDisplay(ranked[2], "source", "") {
		t.Fatal("assert failed: boardDisplay(ranked[1], \"source\", \"\") == boardDisplay(ranked[2], \"source\", \"\")")
	}
	if !(boardDisplay(ranked[4], "title", "") == "C++ timing" && cqAckNumber(ranked[4], "matched_terms") == 2) {
		t.Fatal("assert failed: !(boardDisplay(ranked[4], \"title\", \"\") == \"C++ timing\" && cqAckNumber(ranked[4], \"matched_terms\") == 2)")
	}
	if !(cqAckNumber(ranked[5], "matched_terms") == 1 && mcpBool(ranked[6], "retracted")) {
		t.Fatal("assert failed: !(cqAckNumber(ranked[5], \"matched_terms\") == 1 && mcpBool(ranked[6], \"retracted\"))")
	}
}

func Test_ResearchRank_ResearchMixedSearchSurfacesAMatchingRepositoryDescriptionBeforeRepeatedPaperTitles(t *testing.T) {
	hits, err := jsonx.Parse(`[
        {"source":"arxiv","title":"Coding agent evaluation"},
        {"source":"arxiv","title":"Coding agent design"},
        {"source":"arxiv","title":"Coding agent"},
        {"source":"github-repos","id":"1","title":"team/cli","summary":"A coding agent for the terminal"},
        {"source":"openalex","title":"Coding only"}
    ]`)
	if err != nil {
		t.Fatal(err)
	}
	ranked := rhMerge(simShardValues(hits), false, nil, "coding agent")
	if boardDisplay(ranked[0], "title", "") != "Coding agent" {
		t.Fatal("assert failed: boardDisplay(ranked[0], \"title\", \"\") != \"Coding agent\"")
	}
	if boardDisplay(ranked[1], "title", "") != "Coding agent evaluation" {
		t.Fatal("assert failed: boardDisplay(ranked[1], \"title\", \"\") != \"Coding agent evaluation\"")
	}
	if boardDisplay(ranked[2], "title", "") != "team/cli" {
		t.Fatal("assert failed: boardDisplay(ranked[2], \"title\", \"\") != \"team/cli\"")
	}
	if boardDisplay(ranked[3], "title", "") != "Coding agent design" {
		t.Fatal("assert failed: boardDisplay(ranked[3], \"title\", \"\") != \"Coding agent design\"")
	}
	if boardDisplay(ranked[4], "title", "") != "Coding only" {
		t.Fatal("assert failed: boardDisplay(ranked[4], \"title\", \"\") != \"Coding only\"")
	}
}

func Test_ResearchRank_ResearchReciprocalRanksCountEachProviderOnceAcrossDOIFormsAndIgnoreFilteredVotes(t *testing.T) {
	hits, err := jsonx.Parse(`[
        {"source":"a","title":"Latency one","doi":"10/a"},
        {"source":"a","title":"Latency one","doi":"10/a"},
        {"source":"a","title":"Latency two","doi":"10/b"},
        {"source":"b","title":"Latency one","doi":"10/a","year":2018},
        {"source":"b","title":"Latency two","doi":"https://doi.org/10/B","summary":"Cache workloads","url":"https://example.org/b"}
    ]`)
	if err != nil {
		t.Fatal(err)
	}
	ranked := rhMerge(simShardValues(hits), false, new(uint32(2020)), "latency latency")
	if !(len(ranked) == 2 && boardDisplay(ranked[0], "title", "") == "Latency two") {
		t.Fatal("assert failed: !(len(ranked) == 2 && boardDisplay(ranked[0], \"title\", \"\") == \"Latency two\")")
	}
	if !(cqAckNumber(ranked[0], "provider_count") == 2 && cqAckNumber(ranked[1], "provider_count") == 1) {
		t.Fatal("assert failed: !(cqAckNumber(ranked[0], \"provider_count\") == 2 && cqAckNumber(ranked[1], \"provider_count\") == 1)")
	}
	if cqAckNumber(ranked[0], "matched_terms") != 1 {
		t.Fatal("assert failed: cqAckNumber(ranked[0], \"matched_terms\") != 1")
	}
	if !(boardDisplay(ranked[0], "summary", "") == "Cache workloads" && boardDisplay(ranked[0], "url", "") == "https://example.org/b") {
		t.Fatal("assert failed: !(boardDisplay(ranked[0], \"summary\", \"\") == \"Cache workloads\" && boardDisplay(ranked[0], \"url\", \"\") == \"https://example.org/b\")")
	}
}
