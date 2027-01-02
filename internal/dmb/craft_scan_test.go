package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_CraftScan_CraftScannerKeepsByteOffsetsAndSkipsQuotedCalls(t *testing.T) {
	text := "é 'draw(0)'\ndraw(fn(\"a,)\"), `(`, 3)\ndraw('it\\'s )', 4)"
	re := compileRule("draw\\(")
	lines := craftLines(text)
	calls := craftCallBodies(text, re)
	if len(calls) != 2 {
		t.Fatal("assert failed: len(calls) != 2")
	}
	if !(craftLine(lines, calls[0].Offset) == 2 && craftLine(lines, calls[1].Offset) == 3) {
		t.Fatal("assert failed: !(craftLine(lines, calls[0].Offset) == 2 && craftLine(lines, calls[1].Offset) == 3)")
	}
	if strings.Join(craftArguments(calls[0].Body), "|") != "fn(\"a,)\")|`(`|3" {
		t.Fatal("assert failed: strings.Join(craftArguments(calls[0].Body), \"|\") != \"fn(\\\"a,)\\\")|`(`|3\"")
	}
	if strings.Join(craftArguments(calls[1].Body), "|") != "'it\\'s )'|4" {
		t.Fatal("assert failed: strings.Join(craftArguments(calls[1].Body), \"|\") != \"'it\\\\'s )'|4\"")
	}
	if len(craftLinesMatching(lines, text, re)) != 3 {
		t.Fatal("assert failed: len(craftLinesMatching(lines, text, re)) != 3")
	}
	if !craftLeavesScope("{ a: '}' } }") {
		t.Fatal("assert failed: !craftLeavesScope(\"{ a: '}' } }\")")
	}
	if craftLeavesScope("{ a: '}' }") {
		t.Fatal("assert failed: craftLeavesScope(\"{ a: '}' }\")")
	}
}

func Test_CraftScan_CraftPythonSourceMasksCommentsAndDocstringsByteForByte(t *testing.T) {
	raw := "'''é\nnote'''\nprint('a#b') # comment"
	src := craftPythonSource(raw)
	if !(len(src) == len(raw) && !strings.Contains(src, "note") && !strings.Contains(src, "comment")) {
		t.Fatal("assert failed: !(len(src) == len(raw) && !strings.Contains(src, \"note\") && !strings.Contains(src, \"comment\"))")
	}
	if !strings.Contains(src, "print('a#b')") {
		t.Fatal("assert failed: !strings.Contains(src, \"print('a#b')\")")
	}
	v2 := craftLines(src)
	v, ok := rt.Find(src, "print")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if craftLine(v2, v) != 3 {
		t.Fatal("assert failed: craftLine(v2, v) != 3")
	}
}
