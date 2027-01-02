package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_IntelCLI_WorkspaceIntelAcceptsOptionsBeforeCommandAndRejectsExtraPaths(t *testing.T) {
	opts, err := wsParse([]string{"--json", "--max-bytes=64", "intel", "task", "."})
	if err != nil {
		t.Fatal(err)
	}
	if !(opts.AsJSON && opts.MaxBytes == 64 && len(opts.Positionals) == 2) {
		t.Fatal("assert failed: !(opts.AsJSON && opts.MaxBytes == 64 && len(opts.Positionals) == 2)")
	}
	if rt.Try(intelArgs(WsOpts{Positionals: []string{"task", ".", "extra"}, MaxBytes: 1400, Limit: 15, Depth: 2, Days: 30.0, Format: "text"})).Err == nil {
		t.Fatal("assert failed: rt.Try(intelArgs(WsOpts{Positionals: []string{\"task\", \".\", \"extra\"}, MaxBytes: 1400, Limit: 15, Depth: 2, Days: 30.0, Format: \"text\"})).Err == nil")
	}
}
