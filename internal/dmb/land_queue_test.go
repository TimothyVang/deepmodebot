package dmb

import (
	"strings"
	"testing"
)

func Test_LandQueue_ALongFailureKeepsItsEndAndWholeCharacters(t *testing.T) {
	var kept strings.Builder
	for range 4001 {
		kept.WriteString("é")
	}
	if landShortened("x"+kept.String()) != kept.String() {
		t.Fatal("assert failed: landShortened(\"x\" + kept.String()) != kept.String()")
	}
	if landShortened("  short \n") != "short" {
		t.Fatal("assert failed: landShortened(\"  short \\n\") != \"short\"")
	}
}
