package dmb

import (
	"math"
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func ptTurnID(turn jsonx.Value) int {
	v, _ := turn.Get("id")
	return rt.Or(v.AsInt(), 0)
}

func ptTurnFrame(tValue jsonx.Value, turns []jsonx.Value, index, requested int, mode PtMode) []string {
	width := max(60, requested)
	var turn jsonx.Value = turns[index]
	var rows []string
	for _, line := range visualStrings(turn, "lines") {
		for _, row := range ptWrap(line, width-6) {
			rows = append(rows, row)
		}
	}
	scene := 18
	grid := ptGrid(width, scene+len(rows)+2, mode)
	ptScene(&grid, tValue, turn, index+1 == len(turns), scene)
	ptDialogBox(&grid, scene, len(rows)+2)
	left := "TURN " + strconv.Itoa(index+1) + "/" + strconv.Itoa(len(turns))
	ptText(&grid, 2, scene, " "+left+" ", 3)
	var dot string
	if mode == PtModeAscii {
		dot = "-"
	} else {
		dot = "·"
	}
	location := ptFold(boardDisplay(tValue, "label", "")) + " " + dot + " #" + strconv.Itoa(ptTurnID(turn))
	var room int
	if width > len(left)+10 {
		room = width - len(left) - 10
	} else {
		room = 0
	}
	ptRight(&grid, width-2, scene, " "+ptCut(location, room)+" ", 2)
	for k := range len(rows) {
		ptText(&grid, 2, scene+1+k, rows[k], 3)
	}
	return ptEmit(grid)
}

func ptPickTurns(turns []jsonx.Value, since int, newest *int) []int {
	var picked []int
	for i := range len(turns) {
		id := ptTurnID(turns[i])
		if id > since {
			picked = append(picked, i)
		}
		*newest = max(*newest, id)
	}
	return picked
}

func ptFrameLines(threads []jsonx.Value, since int, last *int, width int, mode PtMode) []string {
	found := last
	if found == nil {
		var v int
		if since == 0 {
			v = 3
		} else {
			v = math.MaxInt
		}
		found = new(v)
	}
	limit := *found
	var dot string
	if mode == PtModeAscii {
		dot = "-"
	} else {
		dot = "·"
	}
	var out []string
	newest := since
	for _, tValue := range threads {
		turns := rulesRows(tValue, "turns")
		picked := ptPickTurns(turns, since, &newest)
		if len(picked) == 0 || limit == 0 {
			continue
		}
		title := ptFold(boardDisplay(tValue, "title", ""))
		header := boardDisplay(tValue, "label", "") + " " + dot + " " + boardDisplay(tValue, "state", "") + " " + dot + " " + title
		out = append(out, ptCut(header, width))
		out = append(out, firstChars(ptFold(boardDisplay(tValue, "url", "")), width))
		var begin int
		if len(picked) > limit {
			begin = len(picked) - limit
		} else {
			begin = 0
		}
		end := len(picked)
		for i := begin; i < end; i++ {
			for _, row := range ptTurnFrame(tValue, turns, picked[i], width, mode) {
				out = append(out, row)
			}
			out = append(out, "")
		}
	}
	if len(out) == 0 {
		var v2 string
		if since > 0 {
			v2 = "arena: no bot turns since " + strconv.Itoa(since)
		} else {
			v2 = "arena: no bot turns yet"
		}
		out = append(out, v2)
	}
	var v3 string
	if newest > 0 {
		v3 = "arena: newest comment " + strconv.Itoa(newest) + " (next: --since " + strconv.Itoa(newest) + ")"
	} else {
		v3 = "arena: no comments yet"
	}
	out = append(out, v3)
	return out
}

func ptFrames(h *Host, threads []jsonx.Value, since int, last *int, width int, ascii, color bool) []string {
	return ptFrameLines(threads, since, last, width, ptMode(h, ascii, color))
}
