package dmb

import (
	"slices"
	"strings"
	"testing"
)

func Test_PrFrameSprites_PRPortraitsAllHaveSixteenRowsOfSixteenPalettePixels(t *testing.T) {
	sprites := decisionFields(ptSprites())
	if sprites.Len() != 8 {
		t.Fatal("assert failed: sprites.Len() != 8")
	}
	for _, kind := range slices.Clone(sprites.Keys()) {
		rows := ptSpriteRows(kind)
		if len(rows) != 16 {
			t.Fatal("assert failed: len(rows) != 16")
		}
		for _, row := range rows {
			if len(row) != 16 {
				t.Fatal("assert failed: len(row) != 16")
			}
			for i := range 16 {
				if !strings.Contains(".0123", row[i:i+1]) {
					t.Fatal("assert failed: !strings.Contains(\".0123\", row[i:i + 1])")
				}
			}
		}
	}
}
