package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_PyStrip_PythonStrippingKeepsOffsetsAndLinesWhileBlankingStringsAndComments(t *testing.T) {
	src := `a = 'é # x' # note
b = """one
# two"""
c = rf'{x}' + buf[0]
d = 'open
e = 1`
	clean := pyStrip(src, false)
	if len(clean) != len(src) {
		t.Fatal("assert failed: len(clean) != len(src)")
	}
	if len(rt.Lines(clean)) != len(rt.Lines(src)) {
		t.Fatal("assert failed: len(rt.Lines(clean)) != len(rt.Lines(src))")
	}
	if !(!strings.Contains(clean, "note") && !strings.Contains(clean, "two") && !strings.Contains(clean, "{x}")) {
		t.Fatal("assert failed: !(!strings.Contains(clean, \"note\") && !strings.Contains(clean, \"two\") && !strings.Contains(clean, \"{x}\"))")
	}
	if !(strings.Contains(clean, "+ buf[0]") && strings.HasSuffix(clean, "e = 1")) {
		t.Fatal("assert failed: !(strings.Contains(clean, \"+ buf[0]\") && strings.HasSuffix(clean, \"e = 1\"))")
	}
	if !strings.Contains(pyStrip(src, true), "rf'{x}'") {
		t.Fatal("assert failed: !strings.Contains(pyStrip(src, true), \"rf'{x}'\")")
	}
}
