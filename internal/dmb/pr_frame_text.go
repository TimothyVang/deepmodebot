package dmb

import (
	"strings"
	"unicode/utf8"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type PtMode int

const (
	PtModeAscii PtMode = iota
	PtModeMono
	PtModeXterm256
	PtModeTrueColor
)

var ptModeNames = [...]string{"Ascii", "Mono", "Xterm256", "TrueColor"}

func (v PtMode) String() string      { return "PtMode." + ptModeNames[v] }
func (v PtMode) EnumNames() []string { return ptModeNames[:] }

func ptMode(h *Host, ascii, color bool) PtMode {
	if ascii {
		return PtModeAscii
	}
	if !color {
		return PtModeMono
	}
	// Explicit --color overrides NO_COLOR in the frames CLI.
	ct := rt.AsciiLower(rt.Or(h.Env.Var("COLORTERM"), ""))
	if ct == "truecolor" || ct == "24bit" || !(rt.Or(h.Env.Var("WT_SESSION"), "") == "") {
		return PtModeTrueColor
	}
	return PtModeXterm256
}

func ptColored(mode PtMode) bool {
	return mode == PtModeTrueColor || mode == PtModeXterm256
}

func ptSgr(fg, bg int, mode PtMode) string {
	// Nearest xterm entries by squared RGB distance for this fixed palette.
	var palette []string
	if mode == PtModeTrueColor {
		palette = []string{"2;224;239;196", "2;163;196;122", "2;79;125;74", "2;29;51;36"}
	} else {
		palette = []string{"5;194", "5;150", "5;65", "5;235"}
	}
	return "\x1b[38;" + palette[fg] + ";48;" + palette[bg] + "m"
}

func ptCut(text string, n int) string {
	if n == 0 {
		return ""
	}
	if utf8.RuneCountInString(text) <= n {
		return text
	}
	return firstChars(text, n-1) + "."
}

func ptSplitLong(word string, n int) []string {
	var parts []string
	width := max(1, n)
	start := 0
	for start < len(word) {
		end := start
		cut := start
		for i := range width {
			if end >= len(word) {
				break
			}
			next := end + rt.DecodeChar(word, end).Len
			if i >= width/2 && strings.Contains("/.:-_,=&?", word[end:next]) {
				cut = next
			}
			end = next
		}
		if end == len(word) || cut == start {
			cut = end
		}
		parts = append(parts, word[start:cut])
		start = cut
	}
	if len(parts) == 0 {
		parts = append(parts, "")
	}
	return parts
}

func ptWrap(text string, n int) []string {
	width := max(1, n)
	var rows []string
	var line strings.Builder
	for _, raw := range rt.Fields(text) {
		word := raw
		if utf8.RuneCountInString(word) > width {
			if !(line.String() == "") {
				rows = append(rows, line.String())
				line.Reset()
			}
			pieces := ptSplitLong(word, width)
			v, _ := rt.Pop(&pieces)
			word = v
			for _, piece := range pieces {
				rows = append(rows, piece)
			}
		}
		if line.String() == "" {
			line.Reset()
			line.WriteString(word)
		} else if utf8.RuneCountInString(line.String())+1+utf8.RuneCountInString(word) <= width {
			line.WriteString(" " + word)
		} else {
			rows = append(rows, line.String())
			line.Reset()
			line.WriteString(word)
		}
	}
	if !(line.String() == "") || len(rows) == 0 {
		rows = append(rows, line.String())
	}
	return rows
}

func ptPages(text string, n int) []rt.Tuple2[string, string] {
	rows := ptWrap(text, n)
	var pages []rt.Tuple2[string, string]
	i := 0
	for i < len(rows) {
		v2 := rows[i]
		v, _ := rt.At(rows, i+1)
		pages = append(pages, rt.Tuple2[string, string]{A: v2, B: v})
		i += 2
	}
	return pages
}
