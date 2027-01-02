package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_ProjectSetup_ProjectInitTranslatesPositionalRootsAndPreservesCheckArguments(t *testing.T) {
	opts, err := projectOptions(projectInitArgs([]string{"--check", "sample", "--root=other", "--json"}))
	if err != nil {
		t.Fatal(err)
	}
	if !(opts.Root == "other" && opts.Check && opts.JSON) {
		t.Fatal("assert failed: !(opts.Root == \"other\" && opts.Check && opts.JSON)")
	}
	if rt.Try(projectOptions([]string{"--root="})).Err == nil {
		t.Fatal("assert failed: rt.Try(projectOptions([]string{\"--root=\"})).Err == nil")
	}
	if rt.Try(projectOptions([]string{"--root"})).Err == nil {
		t.Fatal("assert failed: rt.Try(projectOptions([]string{\"--root\"})).Err == nil")
	}
	if rt.Try(projectOptions([]string{"--unsupported"})).Err == nil {
		t.Fatal("assert failed: rt.Try(projectOptions([]string{\"--unsupported\"})).Err == nil")
	}
}
