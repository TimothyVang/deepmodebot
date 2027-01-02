package dmb

import (
	"testing"
)

func Test_PrFrameGrid_PRFrameGridEmitsPairedPixelsAndResetsEachColoredRow(t *testing.T) {
	grid := ptGrid(3, 1, PtModeXterm256)
	ptPixels(&grid, 0, 0, 1, 2)
	ptPixels(&grid, 1, 0, 1, 2)
	ptPixels(&grid, 2, 0, 3, 3)
	if ptEmit(grid)[0] != "\x1b[38;5;150;48;5;65m▀▀\x1b[38;5;235;48;5;235m \x1b[0m" {
		t.Fatal("assert failed: ptEmit(grid)[0] != \"\\x1b[38;5;150;48;5;65m▀▀\\x1b[38;5;235;48;5;235m \\x1b[0m\"")
	}
	if !(ptShade(3, 3, false) == "█" && ptShade(0, 2, true) == "_") {
		t.Fatal("assert failed: !(ptShade(3, 3, false) == \"█\" && ptShade(0, 2, true) == \"_\")")
	}
	if ptSgr(3, 0, PtModeTrueColor) != "\x1b[38;2;29;51;36;48;2;224;239;196m" {
		t.Fatal("assert failed: ptSgr(3, 0, PtModeTrueColor) != \"\\x1b[38;2;29;51;36;48;2;224;239;196m\"")
	}
}
