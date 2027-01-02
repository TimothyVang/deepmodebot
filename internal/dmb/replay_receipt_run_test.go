package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_ReplayReceiptRun_ReplayPreflightRejectsMissingOrMalformedTimeoutWithoutRunningACandidate(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/root"); err != nil {
		t.Fatal(err)
	}
	record, err := replayParse(`{"task":"task","candidate":"repo","measurements":"measurements.json","attempt":"one"}`)
	if err != nil {
		t.Fatal(err)
	}
	bad, err := replayParse(`{"image":"name","timeout":"12"}`)
	if err != nil {
		t.Fatal(err)
	}
	if rt.Try(replayInputs(h, "/root", record, bad)).Err == nil {
		t.Fatal("assert failed: rt.Try(replayInputs(h, \"/root\", record, bad)).Err == nil")
	}
	v, err := replayParse(`{"image":"name","timeout":12}`)
	if err != nil {
		t.Fatal(err)
	}
	inputs, err := replayInputs(h, "/root", record, v)
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(inputs, []string{"task", "repo", "measurements.json", "one", "name", "12"}) {
		t.Fatal("assert failed: !rt.Equal(inputs, []string{\"task\", \"repo\", \"measurements.json\", \"one\", \"name\", \"12\"})")
	}
}
