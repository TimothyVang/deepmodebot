package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_MemoryRank_FTSKeepsASCIIPrefixTermsIncludingDuplicatesUpToTwelve(t *testing.T) {
	if ftsQuery("A 1 __ x_y-B2: AB!AB") != "__* OR x_y* OR b2* OR ab* OR ab*" {
		t.Fatal("assert failed: ftsQuery(\"A 1 __ x_y-B2: AB!AB\") != \"__* OR x_y* OR b2* OR ab* OR ab*\"")
	}
	if ftsQuery("a-1@") != "" {
		t.Fatal("assert failed: ftsQuery(\"a-1@\") != \"\"")
	}
	query := ftsQuery("aa bb cc dd ee ff gg hh ii jj kk ll mm")
	if query != "aa* OR bb* OR cc* OR dd* OR ee* OR ff* OR gg* OR hh* OR ii* OR jj* OR kk* OR ll*" {
		t.Fatal("assert failed: query != \"aa* OR bb* OR cc* OR dd* OR ee* OR ff* OR gg* OR hh* OR ii* OR jj* OR kk* OR ll*\"")
	}
}

func Test_MemoryRank_PinnedItemsUseRawScoreAndTheFirstCleanItemCanExceedBudget(t *testing.T) {
	rows := []MemoryRow{MemoryRow{ID: 1, Entry: MemoryEntry{Key: "small", Kind: "fact", Content: "a", Priority: 0, TokensEst: 1}}, MemoryRow{ID: 2, Entry: MemoryEntry{Key: "big", Kind: "fact", Content: "b", Priority: 0, TokensEst: 10}, Boost: 1.0}, MemoryRow{ID: 3, Entry: MemoryEntry{Key: "flag", Kind: "fact", Content: "c", Priority: 0}, Boost: 2.0, IsFlagged: true}, MemoryRow{ID: 4, Entry: MemoryEntry{Key: "hit", Kind: "fact", Content: "d", Priority: 2}, Boost: 5.0}}
	payload := MemoryPayload{Repo: "test", BudgetTokens: 2, Items: []MemoryEntry{}}
	chosen := selectMemories(rows, 0.0, 5, &payload)
	if !(len(chosen) == 1 && chosen[0] == 2) {
		t.Fatal("assert failed: !(len(chosen) == 1 && chosen[0] == 2)")
	}
	if payload.UsedTokens != 10 {
		t.Fatal("assert failed: payload.UsedTokens != 10")
	}
	if rt.Or(payload.FlaggedDropped, 0) != 1 {
		t.Fatal("assert failed: rt.Or(payload.FlaggedDropped, 0) != 1")
	}
	if payload.Items[0].Score != 5.0 {
		t.Fatal("assert failed: payload.Items[0].Score != 5.0")
	}
	if len(selectMemories(rows, 0.0, 0, &payload)) != 0 {
		t.Fatal("assert failed: len(selectMemories(rows, 0.0, 0, &payload)) != 0")
	}
	if !(len(payload.Items) == 0 && payload.FlaggedDropped == nil && payload.UsedTokens == 0) {
		t.Fatal("assert failed: !(len(payload.Items) == 0 && payload.FlaggedDropped == nil && payload.UsedTokens == 0)")
	}
}

func Test_MemoryRank_OrdinaryNotesRankByScorePerTokenWithStableTiesAndAOneTokenFloor(t *testing.T) {
	rows := []MemoryRow{MemoryRow{ID: 8, Entry: MemoryEntry{Key: "long", Kind: "fact", Content: "a", Priority: 1, TokensEst: 4}}, MemoryRow{ID: 6, Entry: MemoryEntry{Key: "first", Kind: "fact", Content: "b", Priority: 3}, Hits: -1, UpdatedAt: 90000.0}, MemoryRow{ID: 4, Entry: MemoryEntry{Key: "second", Kind: "fact", Content: "c", Priority: 3}, UpdatedAt: 86400.0}, MemoryRow{ID: 2, Entry: MemoryEntry{Key: "old", Kind: "fact", Content: "d", TokensEst: 1, Priority: 2}, Hits: 1}}
	payload := MemoryPayload{Repo: "test", BudgetTokens: 3, Items: []MemoryEntry{}}
	chosen := selectMemories(rows, 86400.0, 4, &payload)
	if !(len(chosen) == 3 && chosen[0] == 2 && chosen[1] == 6 && chosen[2] == 4) {
		t.Fatal("assert failed: !(len(chosen) == 3 && chosen[0] == 2 && chosen[1] == 6 && chosen[2] == 4)")
	}
	if payload.UsedTokens != 3 {
		t.Fatal("assert failed: payload.UsedTokens != 3")
	}
	if payload.Items[0].Score != 1.431 {
		t.Fatal("assert failed: payload.Items[0].Score != 1.431")
	}
	if payload.Items[1].TokensEst != 1 {
		t.Fatal("assert failed: payload.Items[1].TokensEst != 1")
	}
	if payload.Items[1].Score != 0.7 {
		t.Fatal("assert failed: payload.Items[1].Score != 0.7")
	}
}
