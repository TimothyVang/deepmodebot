package dmb

import (
	"strings"
	"unicode/utf8"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type PtCell struct {
	Ch uint32
	Fg int
	Bg int
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *PtCell) SetDefaults() {
	v.Fg = 3
}

type PtGrid struct {
	W     int
	H     int
	Mode  PtMode
	Cells []PtCell
}

func ptGrid(width, height int, mode PtMode) PtGrid {
	return PtGrid{W: width, H: height, Mode: mode, Cells: rt.Filled[PtCell](width*height, PtCell{Ch: uint32(32), Fg: 3})}
}

func ptText(grid *PtGrid, x, y int, s string, fg int) {
	if y >= grid.H {
		return
	}
	column := x
	for ch := range rt.Chars(s) {
		if column >= grid.W {
			break
		}
		grid.Cells[y*grid.W+column] = PtCell{Ch: ch, Fg: fg}
		column++
	}
}

func ptRight(grid *PtGrid, end, y int, s string, fg int) {
	lenValue := utf8.RuneCountInString(s)
	if lenValue <= end {
		ptText(grid, end-lenValue, y, s, fg)
		return
	}
	prefixValue := firstChars(s, lenValue-end)
	ptText(grid, 0, y, s[len(prefixValue):], fg)
}

func ptShade(top, bot int, ascii bool) string {
	if top >= 2 && bot >= 2 {
		if ascii {
			return "#"
		}
		if top == 3 && bot == 3 {
			return "█"
		}
		return "▓"
	}
	if top >= 2 {
		if ascii {
			return "\""
		}
		return "▀"
	}
	if bot >= 2 {
		if ascii {
			return "_"
		}
		return "▄"
	}
	if top > 0 || bot > 0 {
		if ascii {
			return ":"
		}
		return "░"
	}
	return " "
}

func ptPixels(grid *PtGrid, x, y int, top, bot int) {
	if x >= grid.W || y >= grid.H {
		return
	}
	cell := PtCell{Ch: uint32(32), Fg: 3}
	if ptColored(grid.Mode) {
		if top == bot {
			cell.Bg = top
		} else {
			cell = PtCell{Ch: uint32(0x2580), Fg: top, Bg: bot}
		}
	} else {
		shade := ptShade(top, bot, grid.Mode == PtModeAscii)
		cell.Ch = rt.DecodeChar(shade, 0).C
	}
	grid.Cells[y*grid.W+x] = cell
}

func ptSprite(grid *PtGrid, x, y int, kind string, scale int) {
	rows := ptSpriteRows(kind)
	for r := range 8 * scale {
		top := rows[2*r/scale]
		bot := rows[(2*r+1)/scale]
		for c := range 16 * scale {
			a := int(top[c/scale])
			b := int(bot[c/scale])
			if a == 46 && b == 46 {
				continue
			}
			var v int
			if a == 46 {
				v = 0
			} else {
				v = a - 48
			}
			var v2 int
			if b == 46 {
				v2 = 0
			} else {
				v2 = b - 48
			}
			ptPixels(grid, x+c, y+r, v, v2)
		}
	}
}

func ptPlatform(grid *PtGrid, cx int, y, half int) {
	end := cx + half
	for x := cx - half; x < end; x++ {
		if x == cx-half || x+1 == cx+half {
			ptPixels(grid, x, y, 0, 1)
		} else {
			ptPixels(grid, x, y, 1, 0)
		}
	}
}

func ptDialogBox(grid *PtGrid, y, height int) {
	ascii := grid.Mode == PtModeAscii
	var v string
	if ascii {
		v = "="
	} else {
		v = "═"
	}
	hValue := strings.Repeat(v, grid.W-2)
	middle := strings.Repeat(" ", grid.W-2)
	var mid string
	if ascii {
		mid = "|" + middle + "|"
	} else {
		mid = "║" + middle + "║"
	}
	var v2 string
	if ascii {
		v2 = "+" + hValue + "+"
	} else {
		v2 = "╔" + hValue + "╗"
	}
	ptText(grid, 0, y, v2, 3)
	end := height - 1
	for i := 1; i < end; i++ {
		ptText(grid, 0, y+i, mid, 3)
	}
	var v3 string
	if ascii {
		v3 = "+" + hValue + "+"
	} else {
		v3 = "╚" + hValue + "╝"
	}
	ptText(grid, 0, y+height-1, v3, 3)
}

func ptEmit(grid PtGrid) []string {
	var lines []string
	colored := ptColored(grid.Mode)
	for y := range grid.H {
		var line strings.Builder
		last := 16
		for x := range grid.W {
			cell := grid.Cells[y*grid.W+x]
			pair := 4*cell.Fg + cell.Bg
			if colored && last != pair {
				line.WriteString(ptSgr(cell.Fg, cell.Bg, grid.Mode))
				last = pair
			}
			line.WriteRune(rune(cell.Ch))
		}
		if colored {
			line.WriteString("\x1b[0m")
		}
		lines = append(lines, line.String())
	}
	return lines
}
