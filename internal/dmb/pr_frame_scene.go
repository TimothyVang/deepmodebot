package dmb

import (
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func ptVoteText(score jsonx.Value, ascii bool) string {
	var pips strings.Builder
	pips.WriteString("VOTE ")
	for _, vote := range rulesRows(score, "votes") {
		subject := rt.Or(vote.AsString(), "")
		switch subject {
		case "PASS":
			var v string
			if ascii {
				v = "*"
			} else {
				v = "●"
			}
			pips.WriteString(v)
		case "FAIL":
			var v string
			if ascii {
				v = "x"
			} else {
				v = "×"
			}
			pips.WriteString(v)
		default:
			var v2 string
			if ascii {
				v2 = "o"
			} else {
				v2 = "○"
			}
			pips.WriteString(v2)
		}
	}
	return pips.String()
}

func ptScoreBar(grid *PtGrid, score jsonx.Value, y, width int) {
	v, _ := score.Get("open")
	open := rt.Or(v.AsInt(), 0)
	v2, _ := score.Get("peak")
	peak := rt.Or(v2.AsInt(), 0)
	ascii := grid.Mode == PtModeAscii
	var bar int
	if width > 6 {
		bar = width - 6
	} else {
		bar = 0
	}
	var fill int
	if peak == 0 {
		fill = 0
	} else {
		fill = min(bar, (bar*open+peak/2)/peak)
	}
	ptText(grid, 2, y+1, "OPEN ", 3)
	var v3 string
	if ascii {
		v3 = "#"
	} else {
		v3 = "█"
	}
	ptText(grid, 7, y+1, strings.Repeat(v3, fill), 3)
	var v4 string
	if ascii {
		v4 = "."
	} else {
		v4 = "░"
	}
	ptText(grid, 7+fill, y+1, strings.Repeat(v4, bar-fill), 2)
	ptText(grid, 2, y+2, strconv.Itoa(open)+"/"+strconv.Itoa(peak), 2)
	var v5 string
	if ascii {
		v5 = "|"
	} else {
		v5 = "│"
	}
	ptText(grid, 0, y+1, v5, 3)
	ptText(grid, 0, y+2, v5, 3)
	var corner string
	if ascii {
		corner = "+"
	} else {
		corner = "└"
	}
	var v6 string
	if ascii {
		v6 = "-"
	} else {
		v6 = "─"
	}
	ptText(grid, 0, y+3, corner+strings.Repeat(v6, width+1), 3)
}

func ptFrameScore(grid *PtGrid, tValue, score jsonx.Value, finalTurn bool, box rt.Tuple2[int, int]) {
	y, width := box.A, box.B
	pr := boardDisplay(tValue, "kind", "") == "pr"
	state := boardDisplay(tValue, "state", "")
	label := rt.AsciiUpper(ptFold(boardDisplay(tValue, "label", "")))
	ptText(grid, 2, y, ptCut(label, width), 3)
	merged := mcpBool(score, "merged")
	if merged || finalTurn && state != "open" {
		var status string
		if merged {
			status = "MERGED"
		} else {
			status = rt.AsciiUpper(state)
		}
		var v int
		if pr {
			v = y
		} else {
			v = y + 2
		}
		ptRight(grid, 2+width, v, status, 2)
	}
	ptScoreBar(grid, score, y, width)
	if pr {
		ptRight(grid, 2+width, y+2, ptVoteText(score, grid.Mode == PtModeAscii), 2)
	}
}

func ptSpeakerInfo(grid *PtGrid, turn jsonx.Value, bottom, width int) {
	ascii := grid.Mode == PtModeAscii
	x := grid.W - width - 2
	rows := []rt.Tuple2[string, int]{rt.Tuple2[string, int]{A: ptFold(boardDisplay(turn, "name", "")), B: 3}}
	detail := boardDisplay(turn, "lens", boardDisplay(turn, "agent", ""))
	if !(detail == "") {
		rows = append(rows, rt.Tuple2[string, int]{A: ptFold(detail), B: 2})
	}
	model := rt.Split(boardDisplay(turn, "model", ""), "/")
	short, _ := rt.Pop(&model)
	if !(short == "") {
		rows = append(rows, rt.Tuple2[string, int]{A: ptFold(short), B: 2})
	}
	head := boardDisplay(turn, "head", "")
	sha := findRule(compileRule("^[0-9a-f]{7,40}$"), head, 0) != nil
	var reference string
	if sha {
		reference = "@" + firstChars(head, 7)
	} else {
		reference = ptFold(head)
	}
	var v string
	if ascii {
		v = "+"
	} else {
		v = "┘"
	}
	ptText(grid, x+width, bottom, v, 3)
	var v2 string
	if ascii {
		v2 = "-"
	} else {
		v2 = "─"
	}
	ptText(grid, x-1, bottom, strings.Repeat(v2, width+1), 3)
	ptText(grid, x, bottom-1, ptCut(reference, width-7), 2)
	timeValue := boardDisplay(turn, "time", "")
	if utf8.RuneCountInString(timeValue) >= 16 {
		prefixValue := firstChars(timeValue, 11)
		ptRight(grid, x+width-1, bottom-1, firstChars(timeValue[len(prefixValue):], 5), 2)
	}
	var v3 string
	if ascii {
		v3 = "|"
	} else {
		v3 = "│"
	}
	ptText(grid, x+width, bottom-1, v3, 3)
	for i := range len(rows) {
		pair := rows[len(rows)-1-i]
		line, fg := pair.A, pair.B
		ptText(grid, x, bottom-2-i, ptCut(line, width-1), fg)
		ptText(grid, x+width, bottom-2-i, v3, 3)
	}
}

func ptScene(grid *PtGrid, tValue, turn jsonx.Value, finalTurn bool, scene int) {
	var scale int
	if grid.W >= 110 && scene >= 32 {
		scale = 2
	} else {
		scale = 1
	}
	sh := 8 * scale
	sw := 16 * scale
	var plat int
	if scene >= 2*sh+2 {
		plat = 1
	} else {
		plat = 0
	}
	var pad int
	if scene > 2*sh+2*plat {
		pad = (scene - 2*sh - 2*plat) / 3
	} else {
		pad = 0
	}
	bottom := scene - pad - plat - sh
	x := max(2, grid.W/12)
	right := grid.W - sw - x
	width := min(34, right-6)
	var kind string
	if boardDisplay(tValue, "kind", "") == "pr" {
		kind = "pr"
	} else {
		kind = "issue"
	}
	if plat > 0 {
		ptPlatform(grid, right+sw/2, pad+sh, sw/2+2)
		ptPlatform(grid, x+sw/2, bottom+sh, sw/2+2)
	}
	ptSprite(grid, right, pad, kind, scale)
	v, _ := turn.Get("after")
	ptFrameScore(grid, tValue, v, finalTurn, rt.Tuple2[int, int]{A: pad + (sh-4)/2, B: width})
	ptSprite(grid, x, bottom, boardDisplay(turn, "kind", ""), scale)
	ptSpeakerInfo(grid, turn, bottom+sh-1, width)
}
