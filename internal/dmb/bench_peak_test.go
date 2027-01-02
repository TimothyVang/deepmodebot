package dmb

import (
	"testing"
)

func Test_BenchPeak_BenchmarkQuotesEmptyArgsQuotesAndTrailingSeparators(t *testing.T) {
	if benchQuote("") != "\"\"" {
		t.Fatal("assert failed: benchQuote(\"\") != \"\\\"\\\"\"")
	}
	if benchQuote("a\"b\\") != `"a\"b\\"` {
		t.Fatal("assert failed: benchQuote(\"a\\\"b\\\\\") != `\"a\\\"b\\\\\"`")
	}
}
