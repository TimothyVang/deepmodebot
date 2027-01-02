package dmb

import (
	"testing"
)

func Test_NetFlags_NetworkFlagsAcceptBothSpellingsInlineValuesAndExplicitFalse(t *testing.T) {
	opts, err := netFlags([]string{"-limit", "10", "--query=x=y", "--json", "-json=F", "--", "extra"}, []string{"query", "limit"}, []string{"json"})
	if err != nil {
		t.Fatal(err)
	}
	if optionValue(opts, "query") != "x=y" {
		t.Fatal("assert failed: optionValue(opts, \"query\") != \"x=y\"")
	}
	if optionValue(opts, "limit") != "10" {
		t.Fatal("assert failed: optionValue(opts, \"limit\") != \"10\"")
	}
	if optionValue(opts, "json") != "false" {
		t.Fatal("assert failed: optionValue(opts, \"json\") != \"false\"")
	}
}
