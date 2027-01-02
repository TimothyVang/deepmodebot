package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_QualityCLI_QualityOptionsDistinguishScanFlagsAndPathsFromExplicitDiffFiles(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	scan, err := cqOptions(h, []string{"--root=/repo", "--files", "a=b.rs", "--metrics=bad", "--metrics", "Fan-Out"})
	if err != nil {
		t.Fatal(err)
	}
	if !(scan.Files && scan.Paths[0] == "a=b.rs" && scan.Metrics[0] == "fan_out") {
		t.Fatal("assert failed: !(scan.Files && scan.Paths[0] == \"a=b.rs\" && scan.Metrics[0] == \"fan_out\")")
	}
	diff, err := cqOptions(h, []string{"diff", "--root", "/repo", "--files=a.rs, ,b.rs", "--files", "c.rs", "--markdown"})
	if err != nil {
		t.Fatal(err)
	}
	if !(!diff.Files && strings.Join(diff.Explicit, ",") == "a.rs,b.rs,c.rs") {
		t.Fatal("assert failed: !(!diff.Files && strings.Join(diff.Explicit, \",\") == \"a.rs,b.rs,c.rs\")")
	}
}

func Test_QualityCLI_QualityOptionsKeepEmptySuppliedValuesDistinctFromMissingFlags(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	ack, err := cqOptions(h, []string{"ack", "--root=/repo", "--fn=", "--reason="})
	if err != nil {
		t.Fatal(err)
	}
	if !(ack.Selector == "" && ack.Reason == "") {
		t.Fatal("assert failed: !(ack.Selector == \"\" && ack.Reason == \"\")")
	}
	if rt.Try(cqOptions(h, []string{"ack", "--root=/repo", "--fn="})).Err == nil {
		t.Fatal("assert failed: rt.Try(cqOptions(h, []string{\"ack\", \"--root=/repo\", \"--fn=\"})).Err == nil")
	}
	hook, err := cqOptions(h, []string{"hook-check", "--event=stop", "--root=/repo", "--no-require-receipt", "--require-receipt"})
	if err != nil {
		t.Fatal(err)
	}
	if !hook.RequireReceipt {
		t.Fatal("assert failed: !hook.RequireReceipt")
	}
	if rt.Try(cqOptions(h, []string{"hook-check", "--event=stop", "--files=a.rs", "--root=/repo"})).Err == nil {
		t.Fatal("assert failed: rt.Try(cqOptions(h, []string{\"hook-check\", \"--event=stop\", \"--files=a.rs\", \"--root=/repo\"})).Err == nil")
	}
	v, err := cqOptions(h, []string{"hook-check", "--help"})
	if err != nil {
		t.Fatal(err)
	}
	if !v.Help {
		t.Fatal("assert failed: !v.Help")
	}
}
