package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// Flag tables contain the vocabulary the detector consumes. Match the entire
// declaration against the compiled table, never a substring of a command.
func rewardFlagTable(lines []string, i int, flags []string, data *rt.Set[int]) {
	if i+len(flags)+1 >= len(lines) || rt.Trim(lines[i+len(flags)+1]) != "]" {
		return
	}
	for j := range len(flags) {
		if rt.Trim(lines[i+j+1]) != "\""+flags[j]+"\"," {
			return
		}
	}
	for j := range len(flags) {
		data.Insert(i + j + 2)
	}
}

func rewardBloodData(text string) rt.Set[int] {
	var data rt.Set[int]
	lines := rt.Lines(text)
	for i := range len(lines) {
		code := rt.Trim(lines[i])
		if code == "priv const SKIP_FLAGS: Vec<str> = [" {
			rewardFlagTable(lines, i, skipFlags, &data)
		} else if code == "priv const SNAPSHOT_FLAGS: Vec<str> = [" {
			rewardFlagTable(lines, i, snapshotFlags, &data)
		} else if i+1 < len(lines) && bloodRuleDescription(code, rt.Trim(lines[i+1])) {
			data.Insert(i + 2)
		}
	}
	return data
}

// Recognize pure membership predicates, not a branch executing the command.
func rewardBloodPredicate(line string) bool {
	if !strings.HasPrefix(line, "if ") || !strings.HasSuffix(line, "{ return true }") || !strings.Contains(line, ".contains(") || strings.Contains(line, "$") {
		return false
	}
	tokens := slopTokens(line, "blood")
	i := 1
	for i < len(tokens) {
		if !cqIdent(tokens[i].Value) || !tokenSequence(tokens, i+1, []string{".", "contains", "(", "<literal>", ")"}) {
			return false
		}
		i += 6
		if tokenSequence(tokens, i, []string{"{", "return", "true", "}"}) {
			return i+4 == len(tokens)
		}
		if !tokenSequence(tokens, i, []string{"&", "&"}) && !tokenSequence(tokens, i, []string{"|", "|"}) {
			return false
		}
		i += 2
	}
	return false
}

// Determine command calls and assertions from the whole token stream. A
// multiline raw string can contain an entire program with apparent call sites.
type BloodRewardCode struct {
	Calls       rt.Set[int]
	Tautologies rt.Set[int]
	Settings    rt.Set[int]
}

func bloodRewardCode(text string) BloodRewardCode {
	result := BloodRewardCode{Calls: rt.Set[int]{}, Tautologies: rt.Set[int]{}, Settings: rt.Set[int]{}}
	tokens := slopTokens(text, "blood")
	end := 0
	for i := range len(tokens) {
		token := tokens[i]
		if token.Value == "maxDiffPixelRatio" || token.Value == "maxDiffPixels" {
			result.Settings.Insert(token.Line)
		}
		if token.Value == "assert" && bloodTrivialAssert(tokens, i) {
			result.Tautologies.Insert(token.Line)
		}
		if i < end || !tokenSequence(tokens, i+1, []string{"("}) {
			continue
		}
		if !ciIn([]string{"run", "exec", "spawn", "command", "shell", "process", "launch", "execute", "cmd", "output", "status"}, rt.AsciiLower(token.Value)) {
			continue
		}
		end = rt.Or(tokens[i+1].Pair, i+1)
		end2 := tokens[end].Line + 1
		for ln := token.Line; ln < end2; ln++ {
			result.Calls.Insert(ln)
		}
	}
	return result
}

func bloodTrivialAssert(tokens []SlopToken, i int) bool {
	if !tokenSequence(tokens, i, []string{"assert", "true"}) {
		return false
	}
	if i+2 == len(tokens) {
		return true
	}
	next := tokens[i+2]
	return next.Value == ";" || next.Value == "}" || next.Line > tokens[i+1].Line
}

func bloodRuleDescription(header, message string) bool {
	if !strings.HasPrefix(header, ".") || !strings.Contains(header, "=> (\"P") || !strings.Contains(header, "\"reward-hack-") {
		return false
	}
	tokens := slopTokens(header, "blood")
	if len(tokens) != 8 || !cqIdent(tokens[1].Value) || !tokenSequence(tokens, 2, []string{"=>", "(", "<literal>", ",", "<literal>", ","}) {
		return false
	}
	return strings.HasPrefix(message, "\"") && !strings.Contains(message, "${") && cqBloodString(message, 0)+1 == len(message) && strings.HasSuffix(message, ",")
}
