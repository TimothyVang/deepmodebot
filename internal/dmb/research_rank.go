package dmb

import (
	"slices"
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type RhVotes struct {
	Sources    rt.Set[string]
	Reciprocal float64
}

type RhRank struct {
	Index      int
	Retracted  bool
	Matched    int
	Title      int
	Exact      bool
	Reciprocal float64
	Round      int
}

func rhVote(votes *RhVotes, positions *rt.Map[string, int], source string) {
	if votes.Sources.Has(source) {
		return
	}
	v, _ := positions.Get(source)
	position := v + 1
	positions.Insert(source, position)
	votes.Sources.Insert(source)
	votes.Reciprocal += 1.0 / (60.0 + float64(position))
}

func rhWords(text string) []string {
	var words []string
	word := ""
	for c := range rt.Chars(rt.AsciiLower(text)) {
		if rt.IsAlphanumeric(c) || (c == 43 || c == 35) && !(word == "") {
			word += string(rune(c))
		} else if !(word == "") {
			words = append(words, rt.Take(&word))
		}
	}
	if !(word == "") {
		words = append(words, word)
	}
	return words
}

func rhQueryTerms(query []string) []string {
	stop := gapStopSet()
	var terms []string
	for _, term := range query {
		if stop.Has(term) || slices.Contains(terms, term) {
			continue
		}
		terms = append(terms, term)
		if len(terms) == 32 {
			break
		}
	}
	return terms
}

func rhPrefer(first bool) int {
	if first {
		return -1
	}
	return 1
}

func rhOrder(a, b RhRank) int {
	if a.Retracted != b.Retracted {
		return rhPrefer(!a.Retracted)
	}
	if a.Matched != b.Matched {
		return rhPrefer(a.Matched > b.Matched)
	}
	if a.Exact != b.Exact {
		return rhPrefer(a.Exact)
	}
	if a.Round != b.Round {
		return rhPrefer(a.Round < b.Round)
	}
	if a.Title != b.Title {
		return rhPrefer(a.Title > b.Title)
	}
	if a.Reciprocal != b.Reciprocal {
		return rhPrefer(a.Reciprocal > b.Reciprocal)
	}
	if a.Index < b.Index {
		return -1
	}
	if a.Index > b.Index {
		return 1
	}
	return 0
}

func rhRank(hits []jsonx.Value, votes []RhVotes, query string) []jsonx.Value {
	words := rhWords(query)
	terms := rhQueryTerms(words)
	var ranks []RhRank
	for i := range len(hits) {
		title := rhWords(boardDisplay(hits[i], "title", ""))
		summary := rhWords(firstChars(boardDisplay(hits[i], "summary", ""), 4096))
		matched := 0
		inTitle := 0
		for _, term := range terms {
			if slices.Contains(title, term) {
				inTitle++
				matched++
			} else if slices.Contains(summary, term) {
				matched++
			}
		}
		ranks = append(ranks, RhRank{
			Index:      i,
			Retracted:  mcpBool(hits[i], "retracted"),
			Matched:    matched,
			Title:      inTitle,
			Exact:      !(len(words) == 0) && rt.Equal(words, title),
			Reciprocal: votes[i].Reciprocal,
		})
	}
	slices.SortStableFunc(ranks, rhOrder)
	var rounds rt.Map[string, int]
	for i := range len(ranks) {
		r := ranks[i]
		source := boardDisplay(hits[r.Index], "source", "")
		key := strconv.Itoa(r.Matched) + ":" + strconv.FormatBool(r.Exact) + ":" + source
		round, _ := rounds.Get(key)
		ranks[i].Round = round
		rounds.Insert(key, round+1)
	}
	slices.SortStableFunc(ranks, rhOrder)
	var results []jsonx.Value
	for _, rank := range ranks {
		fields := decisionFields(hits[rank.Index])
		fields.Insert("matched_terms", cockpitNum(rank.Matched))
		fields.Insert("query_terms", cockpitNum(len(terms)))
		fields.Insert("provider_count", cockpitNum(votes[rank.Index].Sources.Len()))
		results = append(results, rulesObj(fields))
	}
	return results
}
