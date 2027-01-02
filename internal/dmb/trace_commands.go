package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type CmdMatch struct {
	Terminal bool
	Masked   bool
}

// Keep the preceding operator for each segment. Unlike the worker gate,
// the transcript matcher splits && but treats a single & as ordinary text.
func traceQuoted(command string, c byte, i *int, quote *byte) bool {
	if c == 92 && *quote != 39 && *i+1 < len(command) {
		*i += 1 + rt.DecodeChar(command, *i+1).Len
		return true
	}
	if *quote != 0 {
		if c == *quote {
			*quote = 0
		}
		*i++
		return true
	}
	if c == 34 || c == 39 {
		*quote = c
		*i++
		return true
	}
	return false
}

func traceSegments(command string) []rt.Tuple2[string, string] {
	var segments []rt.Tuple2[string, string]
	sep := ""
	var quote byte
	start := 0
	i := 0
	for i < len(command) {
		c := command[i]
		if traceQuoted(command, c, &i, &quote) {
			continue
		}
		end := i
		if c == 35 && (i == start || rt.IsSpace(rt.DecodeChar(command, rt.FloorCharBoundary(command, i-1)).C)) {
			for i < len(command) && command[i] != 10 {
				i++
			}
		}
		double := (c == 38 || c == 124) && i+1 < len(command) && command[i+1] == c
		if i == end && !double && c != 59 && c != 124 && c != 10 {
			i++
			continue
		}
		word := rt.Trim(command[start:end])
		if !(word == "") {
			segments = append(segments, rt.Tuple2[string, string]{A: word, B: sep})
		}
		if i == len(command) {
			return segments
		}
		var v int
		if double {
			v = 2
		} else {
			v = 1
		}
		start = i + v
		sep = command[i:start]
		i = start
	}
	last := rt.Trim(command[start:len(command)])
	if !(last == "") {
		segments = append(segments, rt.Tuple2[string, string]{A: last, B: sep})
	}
	return segments
}

// Protect Windows path separators before shlex processes escaping. Quoted
// newlines survive, while an unquoted backslash-newline joins physical lines.
func traceProtected(text string) string {
	var out strings.Builder
	i := 0
	for i < len(text) {
		ch := rt.DecodeChar(text, i)
		i += ch.Len
		if ch.C == 92 && i < len(text) {
			subject := text[i]
			switch subject {
			case 92, 34, 39, 32, 9, 13, 10:
			default:
				out.WriteString("/")
				continue
			}
		}
		out.WriteRune(rune(ch.C))
	}
	return out.String()
}

func traceEscape(input string, quote uint32, i *int, word *string) bool {
	if quote != 39 && *i < len(input) {
		next := rt.DecodeChar(input, *i)
		n := next.C
		if quote == 0 || n == 34 || n == 92 || n == 36 || n == 96 || n == 10 {
			if n != 10 || quote != 0 {
				*word += string(rune(n))
			}
			*i += next.Len
			return true
		}
	}
	return false
}

func traceStripPrefix(tokens []string) []string {
	first := 0
	for first < len(tokens) {
		tValue := tokens[first]
		if tValue == "time" || tValue == "sudo" || tValue == "env" || receiptAssignment(tValue) {
			first++
		} else if tValue == "cd" && first+1 < len(tokens) {
			first += 2
		} else {
			break
		}
	}
	return slices.Clone(tokens[first:len(tokens)])
}

func traceTokens(text string) []string {
	input := traceProtected(text)
	var tokens []string
	word := ""
	started := false
	var quote uint32
	i := 0
	for i < len(input) {
		current := rt.DecodeChar(input, i)
		i += current.Len
		c := current.C
		if quote == 0 && rt.IsSpace(c) {
			if started {
				tokens = append(tokens, word)
				word = ""
				started = false
			}
			continue
		}
		started = true
		if quote == 0 && (c == 34 || c == 39) {
			if c == 34 {
				quote = 34
			} else {
				quote = 39
			}
			continue
		}
		if quote != 0 && c == quote {
			quote = 0
			continue
		}
		if c == 92 && traceEscape(input, quote, &i, &word) {
			continue
		}
		word += string(rune(c))
	}
	if quote != 0 {
		return []string{}
	}
	if started {
		tokens = append(tokens, word)
	}
	return traceStripPrefix(tokens)
}

func traceMasking(tokens []string, sep string) bool {
	if len(tokens) == 0 {
		return false
	}
	head := boardCmdBase(tokens[0])
	ok2 := head == "exit"
	if ok2 {
		v, ok := rt.At(tokens, 1)
		if !ok {
			v = "0"
		}
		ok2 = v == "0"
	}
	exitZero := ok2
	switch sep {
	case "||":
		return exitZero || traceNoop(head)
	case ";", "\n":
		return exitZero || head == "true" || head == ":" || head == "echo" || head == "printf"
	case "|":
		switch head {
		case "cat", "tee", "head", "tail", "true", ":", "wc", "type", "more", "less":
			return true
		default:
			return false
		}
	default:
		return false
	}
}

func traceNoop(head string) bool {
	switch head {
	case "echo", "printf", "true", ":", "cat", "type":
		return true
	default:
		return false
	}
}

type TraceSegment struct {
	Words []string
	Noop  bool
}

func traceParseCommand(command string) ([]TraceSegment, bool) {
	var parsed []rt.Tuple2[[]string, string]
	for _, item := range traceSegments(command) {
		parsed = append(parsed, rt.Tuple2[[]string, string]{A: traceTokens(item.A), B: item.B})
	}
	masked := false
	for len(parsed) > 1 {
		pair := parsed[len(parsed)-1]
		tokens, sep := pair.A, pair.B
		if !traceMasking(tokens, sep) {
			break
		}
		masked = true
		_, ok := rt.Pop(&parsed)
		if !ok {
			break
		}
	}
	var out []TraceSegment
	for _, item2 := range parsed {
		if len(item2.A) == 0 {
			continue
		}
		out = append(out, TraceSegment{Words: workerCanonical(item2.A), Noop: traceNoop(boardCmdBase(item2.A[0]))})
	}
	return out, masked
}

func traceNarrowing(token string) string {
	for _, flag := range []string{"--help", "-h", "--version", "-V", "--no-run", "--collect-only", "--co", "--list", "-k", "--deselect", "--skip"} {
		if token == flag || strings.HasPrefix(flag, "--") && strings.HasPrefix(token, flag+"=") {
			return flag
		}
	}
	if strings.HasPrefix(token, "-k") {
		return "-k"
	}
	return ""
}

func traceRuns(segment, want TraceSegment) bool {
	if segment.Noop || len(segment.Words) < len(want.Words) {
		return false
	}
	for i := range len(want.Words) {
		if segment.Words[i] != want.Words[i] {
			return false
		}
	}
	end := len(segment.Words)
	for i := len(want.Words); i < end; i++ {
		flag := traceNarrowing(segment.Words[i])
		if flag == "" {
			continue
		}
		var known bool
		found := false
		for _, tok := range want.Words {
			if traceNarrowing(tok) == flag {
				known = true
				found = true
				break
			}
		}
		if !found {
			known = false
		}
		if !known {
			return false
		}
	}
	return true
}

func traceMatchCommand(claim, command string) *CmdMatch {
	wanted, _ := traceParseCommand(claim)
	ran, masked := traceParseCommand(command)
	if len(wanted) == 0 || len(ran) == 0 {
		return nil
	}
	for _, want := range wanted {
		var found bool
		found2 := false
		for _, segment := range ran {
			if traceRuns(segment, want) {
				found = true
				found2 = true
				break
			}
		}
		if !found2 {
			found = false
		}
		if !found {
			return nil
		}
	}
	terminal := traceRuns(ran[len(ran)-1], wanted[len(wanted)-1])
	return new(CmdMatch{Terminal: terminal, Masked: masked})
}
