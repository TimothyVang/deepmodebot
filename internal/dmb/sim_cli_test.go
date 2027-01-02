package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_SimCLI_SIMAcceptsRepeatedListsAndDistinguishesOmittedOutcomeFlagsFromEmptyLists(t *testing.T) {
	opts, err := simArgs([]string{"record", "--fixed", "--missed", "x", "--missed", "y", "--no-accepted"})
	if err != nil {
		t.Fatal(err)
	}
	if !(!opts.Accepted && rt.Equal(opts.Missed, new([]string{"x", "y"}))) {
		t.Fatal("assert failed: !(!opts.Accepted && rt.Equal(opts.Missed, new([]string{\"x\", \"y\"})))")
	}
	found := opts.Fixed
	if found == nil {
		found = new([]string{"missing"})
	}
	if len(*found) != 0 {
		t.Fatal("assert failed: len(*found) != 0")
	}
	check, err := simArgs([]string{"--files", "a,b", "c", "--advisory"})
	if err != nil {
		t.Fatal(err)
	}
	if !(rt.Equal(check.Files, []string{"a", "b", "c"}) && check.Advisory) {
		t.Fatal("assert failed: !(rt.Equal(check.Files, []string{\"a\", \"b\", \"c\"}) && check.Advisory)")
	}
	if rt.Try(simArgs([]string{"init", "--root", "--force"})).Err == nil {
		t.Fatal("assert failed: rt.Try(simArgs([]string{\"init\", \"--root\", \"--force\"})).Err == nil")
	}
	v, err := simArgs([]string{})
	if err != nil {
		t.Fatal(err)
	}
	if v.Cmd != "check" {
		t.Fatal("assert failed: v.Cmd != \"check\"")
	}
}
