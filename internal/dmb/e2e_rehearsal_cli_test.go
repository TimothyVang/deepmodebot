package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_E2eRehearsalCLI_RehearsalParserKeepsCommandFlagsDistinctAndNormalizesTheOldRecordRoundSpelling(t *testing.T) {
	opts, err := e2eRehArgs([]string{"record-round", "--slug", "demo", "--video", "run.webm", "--duration-sec", "5", "--beats-covered", "a, ,b", "--auto-gate-ok"})
	if err != nil {
		t.Fatal(err)
	}
	if !(opts.Cmd == "record-run" && opts.Duration == 5.0 && opts.AutoOK) {
		t.Fatal("assert failed: !(opts.Cmd == \"record-run\" && opts.Duration == 5.0 && opts.AutoOK)")
	}
	if !(len(opts.Beats) == 2 && opts.Beats[1] == "b") {
		t.Fatal("assert failed: !(len(opts.Beats) == 2 && opts.Beats[1] == \"b\")")
	}
	if rt.Try(e2eRehArgs([]string{"approve", "--strict"})).Err == nil {
		t.Fatal("assert failed: rt.Try(e2eRehArgs([]string{\"approve\", \"--strict\"})).Err == nil")
	}
	if rt.Try(e2eRehArgs([]string{"record-run", "--duration-sec", "no"})).Err == nil {
		t.Fatal("assert failed: rt.Try(e2eRehArgs([]string{\"record-run\", \"--duration-sec\", \"no\"})).Err == nil")
	}
}
