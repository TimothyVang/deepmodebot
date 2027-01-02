package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_Pattern_OrderedMatchingHonorsBoundariesGroupingGreedyAndLazyRepetitions(t *testing.T) {
	var rules rt.Map[string, Pattern]
	rules.Insert("case", compileRule(`(?i)\b(?:hello|hi)\s+([a-z]{2,4})(\d+)?\b`))
	hits := captures(rules, "case", "this HI you123 HELLO mary")
	if len(hits) != 2 {
		t.Fatal("assert failed: len(hits) != 2")
	}
	if !(hits[0].Groups[1] == "you" && hits[0].Groups[2] == "123") {
		t.Fatal("assert failed: !(hits[0].Groups[1] == \"you\" && hits[0].Groups[2] == \"123\")")
	}
	if !(hits[1].Groups[1] == "mary" && hits[1].Groups[2] == "") {
		t.Fatal("assert failed: !(hits[1].Groups[1] == \"mary\" && hits[1].Groups[2] == \"\")")
	}
	rules.Insert("lazy", compileRule("a.*?b"))
	if replaceMatches(rules, "lazy", "ab abb", "X") != "X Xb" {
		t.Fatal("assert failed: replaceMatches(rules, \"lazy\", \"ab abb\", \"X\") != \"X Xb\"")
	}
	rules.Insert("long", compileRule("^(?:a|aa)*b$"))
	if matches(rules, "long", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa") {
		t.Fatal("assert failed: matches(rules, \"long\", \"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\")")
	}
}
