package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_E2eCLI_E2eCaptureFlagsSupportReplaySourceAndPreserveExplicitCaps(t *testing.T) {
	opts, err := e2eOptions("record", []string{"--browser", "local", "--seconds", "37", "source", "--output", "out", "--command-seconds", "2", "--max-frames", "19"})
	if err != nil {
		t.Fatal(err)
	}
	if !(opts.Seconds == 37 && opts.CommandSeconds == 2 && opts.MaxFrames == 19) {
		t.Fatal("assert failed: !(opts.Seconds == 37 && opts.CommandSeconds == 2 && opts.MaxFrames == 19)")
	}
	if !(rt.Or(opts.Source, "") == "source" && opts.Browser == "local") {
		t.Fatal("assert failed: !(rt.Or(opts.Source, \"\") == \"source\" && opts.Browser == \"local\")")
	}
	if rt.Try(e2eOptions("record", []string{"--seconds", "-1"})).Err == nil {
		t.Fatal("assert failed: rt.Try(e2eOptions(\"record\", []string{\"--seconds\", \"-1\"})).Err == nil")
	}
	if rt.Try(e2eOptions("design", []string{"source", "--out", "dir"})).Err == nil {
		t.Fatal("assert failed: rt.Try(e2eOptions(\"design\", []string{\"source\", \"--out\", \"dir\"})).Err == nil")
	}
}
