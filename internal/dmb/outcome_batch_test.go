package dmb

import (
	"slices"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_OutcomeBatch_OutcomeBatchRoundsElapsedSecondsToNearestEven(t *testing.T) {
	if evalSeconds(500000000) != 0 {
		t.Fatal("assert failed: evalSeconds(500000000) != 0")
	}
	if evalSeconds(1500000000) != 2 {
		t.Fatal("assert failed: evalSeconds(1500000000) != 2")
	}
	if evalSeconds(2500000000) != 2 {
		t.Fatal("assert failed: evalSeconds(2500000000) != 2")
	}
	if evalSeconds(2500000001) != 3 {
		t.Fatal("assert failed: evalSeconds(2500000001) != 3")
	}
}

func Test_OutcomeBatch_OutcomeBatchKeepsSuppliedEnvironmentAndRefusesToReopenEvidence(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/sandbox"); err != nil {
		t.Fatal(err)
	}
	var env rt.Map[string, string]
	env.Insert("TMP", "elsewhere")
	env.Insert("CUSTOM", "kept")
	values, err := evalEnvironment(h, "/sandbox", env)
	if err != nil {
		t.Fatal(err)
	}
	if !(len(values) == 4 && slices.Contains(values, "CUSTOM=kept") && !slices.Contains(values, "TMP=elsewhere")) {
		t.Fatal("assert failed: !(len(values) == 4 && slices.Contains(values, \"CUSTOM=kept\") && !slices.Contains(values, \"TMP=elsewhere\"))")
	}
	fd, err := evalNewFile(h, "/sandbox", "events.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.Close(fd); err != nil {
		t.Fatal(err)
	}
	var rejected bool
	subject := rt.Try(evalNewFile(h, "/sandbox", "events.jsonl"))
	if subject.Err != nil {
		rejected = true
	} else {
		evalCloseFile(h, subject.Value)
		rejected = false
	}
	if !rejected {
		t.Fatal("assert failed: !rejected")
	}
}
