package dmb

import (
	"math"
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type MemoryRow struct {
	ID        int64
	Entry     MemoryEntry
	Hits      int64
	UpdatedAt float64
	Boost     float64
	IsFlagged bool
}

// Only ASCII words of two bytes or more are valid FTS prefix terms.
func ftsQuery(raw string) string {
	var tokens []string
	start := 0
	end := len(raw)
	for i := 0; i <= end; i++ {
		if i < len(raw) && (rt.IsASCIIAlnum(raw[i]) || raw[i] == 95) {
			continue
		}
		if i-start >= 2 {
			term := rt.AsciiLower(raw[start:i])
			tokens = append(tokens, term+"*")
			if len(tokens) == 12 {
				break
			}
		}
		start = i + 1
	}
	return strings.Join(tokens, " OR ")
}

func priorityWeight(priority int64) float64 {
	switch priority {
	case 0:
		return 4.0
	case 1:
		return 2.4
	case 2:
		return 1.4
	case 3:
		return 0.7
	default:
		return 1.0
	}
}

func decayLambda(priority int64) float64 {
	switch priority {
	case 0:
		return 0.004
	case 1:
		return 0.02
	case 3:
		return 0.18
	default:
		return 0.05
	}
}

func scoreRow(row MemoryRow, now float64) float64 {
	priority := row.Entry.Priority
	var age float64
	if now > row.UpdatedAt {
		age = (now - row.UpdatedAt) / 86400.0
	} else {
		age = 0.0
	}
	decay := math.Exp(-decayLambda(priority) * age)
	frequency := 0.15 * math.Log(1.0+float64(max(row.Hits, 0)))
	return (priorityWeight(priority) + row.Boost + frequency) * decay
}

type RankedMemory struct {
	Index  int
	Pinned bool
	Score  float64
	Tokens int64
	Rank   float64
}

func compareMemory(a, b RankedMemory) int {
	if a.Pinned != b.Pinned {
		if a.Pinned {
			return -1
		}
		return 1
	}
	if a.Rank > b.Rank {
		return -1
	}
	if a.Rank < b.Rank {
		return 1
	}
	// Preserve the original query order for equal scores.
	if a.Index < b.Index {
		return -1
	}
	if a.Index > b.Index {
		return 1
	}
	return 0
}

func selectMemories(rows []MemoryRow, now float64, limit int, payload *MemoryPayload) []int64 {
	var ranked []RankedMemory
	for i := range len(rows) {
		row := rows[i]
		pinned := row.Entry.Priority == 0
		score := scoreRow(row, now)
		tokens := max(1, row.Entry.TokensEst)
		var rank float64
		if pinned {
			rank = score
		} else {
			rank = score / float64(tokens)
		}
		ranked = append(ranked, RankedMemory{Index: i, Pinned: pinned, Score: score, Tokens: tokens, Rank: rank})
	}
	slices.SortStableFunc(ranked, compareMemory)
	var chosen []int64
	dropped := 0
	payload.Items = payload.Items[:0]
	payload.UsedTokens = 0
	for _, candidate := range ranked {
		if len(chosen) >= limit {
			break
		}
		// The first clean note is retained even when it exceeds the token budget.
		if !(len(chosen) == 0) && (payload.UsedTokens > payload.BudgetTokens || candidate.Tokens > payload.BudgetTokens-payload.UsedTokens) {
			continue
		}
		row := rows[candidate.Index]
		if row.IsFlagged {
			dropped++
			continue
		}
		item := rt.Clone(row.Entry)
		item.TokensEst = candidate.Tokens
		item.Score = math.Round(candidate.Score*1000.0) / 1000.0
		payload.Items = append(payload.Items, item)
		payload.UsedTokens += candidate.Tokens
		chosen = append(chosen, row.ID)
	}
	if dropped > 0 {
		payload.FlaggedDropped = new(dropped)
	} else {
		payload.FlaggedDropped = nil
	}
	return chosen
}
