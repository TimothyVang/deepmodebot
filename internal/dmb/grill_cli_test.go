package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_GrillCLI_GrillParsesMultipleFileSetsAndPreservesCheckCommandOrder(t *testing.T) {
	opts, err := grillParse("bundle", []string{"--root", ".", "--files", "a", "b", "--check-cmd", "one", "--files", "c", "--check-cmd", "two"})
	if err != nil {
		t.Fatal(err)
	}
	found := opts.Files
	if found == nil {
		found = new([]string{})
	}
	if strings.Join(*found, ",") != "a,b,c" {
		t.Fatal("assert failed: strings.Join(*found, \",\") != \"a,b,c\"")
	}
	if strings.Join(opts.Commands, ",") != "one,two" {
		t.Fatal("assert failed: strings.Join(opts.Commands, \",\") != \"one,two\"")
	}
	if rt.Try(grillParse("init", []string{"--root", ".", "--strict"})).Err == nil {
		t.Fatal("assert failed: rt.Try(grillParse(\"init\", []string{\"--root\", \".\", \"--strict\"})).Err == nil")
	}
}
