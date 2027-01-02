package dmb

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type ChartToken struct {
	Image string
	Line  int
}

func chartCannot(file string, line int, words string) UsageError {
	return UsageError{Message: "The command cannot read the config " + file + " at line " + strconv.Itoa(line) + ". " + words}
}

func chartShown(c uint32) string {
	raw := ""
	raw += string(rune(uint32(c)))
	if c >= 32 && c < 127 {
		return "\"" + raw + "\""
	}
	digits := "0123456789ABCDEF"
	n := int(c)
	hexValue := ""
	for n > 0 || len(hexValue) < 4 {
		i := n % 16
		digit := digits[i : i+1]
		hexValue = digit + hexValue
		n = n / 16
	}
	if c <= 127 {
		return "U+" + hexValue
	}
	return "\"" + raw + "\" (U+" + hexValue + ")"
}

func chartLetter(c byte) bool {
	return c >= 65 && c <= 90 || c >= 97 && c <= 122
}

func chartWordChar(c byte) bool {
	return chartLetter(c) || c == 95 || c >= 48 && c <= 57
}

func chartWordOK(file string, line int, word string) error {
	if strings.HasPrefix(word, "WF_") || strings.HasPrefix(word, "SF_") {
		prefixValue := word[:3]
		return chartCannot(file, line, "TLC reads "+prefixValue+" at the start of a word as a TLA+ keyword, so it cannot read "+word+" as a name.")
	}
	if word == "_" {
		return nil
	}
	for i := range len(word) {
		if chartLetter(word[i]) {
			return nil
		}
	}
	if strings.Contains(word, "_") {
		var parts []string
		start := 0
		for i := range len(word) {
			if word[i] != 95 {
				continue
			}
			if start < i {
				parts = append(parts, word[start:i])
			}
			parts = append(parts, "_")
			start = i + 1
		}
		if start < len(word) {
			parts = append(parts, word[start:])
		}
		split := strings.Join(parts, " ")
		return chartCannot(file, line, "TLC splits "+word+" into "+split+", because a name needs a letter.")
	}
	v, err := rt.ParseCount(word)
	if err != nil {
		v = 2147483648
	}
	if v > 2147483647 {
		return chartCannot(file, line, "TLC cannot read a number above 2147483647, such as "+word+".")
	}
	return nil
}

func chartStringEnd(file string, line int, text string, start int) (int, error) {
	i := start + 1
	for i < len(text) {
		c := text[i]
		if c == 34 {
			return i + 1, nil
		}
		if c == 10 {
			return 0, chartCannot(file, line, "A string starts here and does not end on its line. Write \\n for a line break in a string.")
		}
		if c == 0 {
			return 0, chartCannot(file, line, "A string has the character U+0000.")
		}
		i++
		if c != 92 || i == len(text) {
			continue
		}
		ch := rt.DecodeChar(text, i)
		if !strings.Contains("\"\\ntrf", text[i:i+ch.Len]) {
			escaped := chartShown(ch.C)
			return 0, chartCannot(file, line, "A string has a backslash before "+escaped+`. A string can use only the escapes \" \\ \n \t \r \f.`)
		}
		i += ch.Len
	}
	return 0, chartCannot(file, line, "A string starts here and does not end.")
}

func chartSymbolEnd(file string, line int, text string, i int) (int, error) {
	if i+1 < len(text) && text[i] < 128 && text[i+1] < 128 {
		two := text[i : i+2]
		if two == "<-" {
			return i + 2, nil
		}
		if ciIn([]string{"[]", "]_", "==", "=<", "!!"}, two) {
			return 0, chartCannot(file, line, "TLC reads "+two+" as one TLA+ symbol, and a config cannot hold it.")
		}
	}
	ch := rt.DecodeChar(text, i)
	if strings.Contains("{}()[],=!", text[i:i+ch.Len]) {
		return i + 1, nil
	}
	var suffix string
	if ch.C > 127 {
		suffix = " outside a string"
	} else {
		suffix = ""
	}
	shown := chartShown(ch.C)
	return 0, chartCannot(file, line, "It cannot read the character "+shown+suffix+". A config can hold only names, numbers, strings, comments, and the symbols { } ( ) [ ] , = ! <-.")
}

func chartCfgTokenEnd(file string, line int, text string, start int) (int, error) {
	if text[start] == 34 {
		v, err := chartStringEnd(file, line, text, start)
		if err != nil {
			return 0, err
		}
		return v, nil
	}
	if !chartWordChar(text[start]) {
		v, err := chartSymbolEnd(file, line, text, start)
		if err != nil {
			return 0, err
		}
		return v, nil
	}
	i := start + 1
	for i < len(text) && chartWordChar(text[i]) {
		i++
	}
	if err := chartWordOK(file, line, text[start:i]); err != nil {
		return 0, err
	}
	return i, nil
}

func chartCommentEnd(file, text string, start int, line *int) (int, error) {
	comment := *line
	depth := 1
	i := start + 2
	for i < len(text) {
		c := text[i]
		i++
		if c == 10 {
			*line++
		}
		if i == len(text) {
			break
		}
		if c == 40 && text[i] == 42 {
			depth++
			i++
		} else if c == 42 && text[i] == 41 {
			depth--
			i++
			if depth == 0 {
				return i, nil
			}
		}
	}
	return 0, chartCannot(file, comment, "A comment starts here and does not end.")
}

func chartTokens(file, raw string) ([]ChartToken, error) {
	if strings.HasPrefix(raw, "\ufeff") {
		return nil, chartCannot(file, 1, "The file starts with a byte order mark. Save it as UTF-8 without one.")
	}
	text := rt.Replace(rt.Replace(raw, "\r\n", "\n"), "\r", "\n")
	var tokens []ChartToken
	i := 0
	line := 1
	last := 1
	for i < len(text) {
		last = line
		c := text[i]
		var next byte
		if i+1 < len(text) {
			next = text[i+1]
		} else {
			next = 0
		}
		if c == 10 {
			line++
			i++
			continue
		}
		if c == 40 && next == 42 {
			v, err := chartCommentEnd(file, text, i, &line)
			if err != nil {
				return nil, err
			}
			i = v
			last = line
		} else if c == 92 && next == 42 {
			for i < len(text) && text[i] != 10 {
				i++
			}
		} else if c == 32 || c == 9 {
			i++
		} else {
			end, err := chartCfgTokenEnd(file, line, text, i)
			if err != nil {
				return nil, err
			}
			tokens = append(tokens, ChartToken{Image: text[i:end], Line: line})
			i = end
		}
	}
	tokens = append(tokens, ChartToken{Image: "", Line: last})
	return tokens, nil
}
