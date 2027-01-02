package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// Only a complete top-level test declaration owns a test scope. Jump over
// balanced production bodies so nested calls and source examples stay inert.
func bloodTestBodies(tokens []SlopToken) []TestBody {
	var out []TestBody
	i := 0
	for i < len(tokens) {
		if tokenSequence(tokens, i, []string{"test", "<literal>", "{"}) {
			if found := braceBody(tokens, i+2, false); found != nil {
				out = append(out, *found)
				i = found.End + 1
				continue
			}
		}
		end := rt.Or(tokens[i].Pair, i)
		i = max(end, i) + 1
	}
	return out
}

func slopInlineRanges(ext, text string) []SlopRange {
	if ext == "rs" {
		return slopRustRanges(text)
	}
	var out []SlopRange
	if ext != "blood" || !strings.Contains(text, "test") {
		return out
	}
	tokens := slopTokens(text, "blood")
	for _, body := range bloodTestBodies(tokens) {
		first := body.Start - 3
		start := tokens[first].Line
		end := tokens[body.End].Line
		// Mixed lines must still be checked for executable production code.
		if first > 0 && tokens[first-1].Line == start {
			start++
		}
		if body.End+1 < len(tokens) && tokens[body.End+1].Line == end {
			end--
		}
		if start <= end {
			out = append(out, SlopRange{Start: start, End: end})
		}
	}
	return out
}

func bloodCheckBody(rel string, tokens []SlopToken, body TestBody, added rt.Set[int], out *[]SlopFinding) {
	line := tokens[body.Start-3].Line
	if body.Start == body.End {
		*out = append(*out, testTheater(rel, line, "test-theater-empty", "Empty test proves nothing."))
		return
	}
	oracle := false
	end := body.End
	for i := body.Start; i < end; i++ {
		if tokens[i].Value != "assert" {
			continue
		}
		oracle = true
		if added.Has(tokens[i].Line) && bloodTrivialAssert(tokens, i) {
			*out = append(*out, testTheater(rel, tokens[i].Line, "test-theater-tautology", "Test assertion always passes."))
		}
	}
	if !oracle {
		*out = append(*out, testTheater(rel, line, "test-theater-no-assert", "Test has zero behavioral assertions."))
	}
}

func bloodTestScan(rel, text string, added rt.Set[int], countFile bool, result *SlopTestResult) bool {
	tokens := slopTokens(text, "blood")
	bodies := bloodTestBodies(tokens)
	for _, body := range bodies {
		if !testTouched(added, tokens[body.Start-3].Line, tokens[body.End].Line) {
			continue
		}
		result.TestTouched = true
		bloodCheckBody(rel, tokens, body, added, &result.Findings)
	}
	if countFile {
		next := 0
		last := 0
		for i := range len(tokens) {
			if next < len(bodies) && i > bodies[next].End {
				next++
			}
			if next < len(bodies) && i >= bodies[next].Start-3 {
				continue
			}
			line := tokens[i].Line
			if line != last && added.Has(line) {
				result.Production++
			}
			last = line
		}
	}
	return !(len(bodies) == 0)
}
