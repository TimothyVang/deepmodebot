package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_LiveViewCLI_LiveViewCommandsKeepTextFlagsAndQuotesApart(t *testing.T) {
	opts, err := lvArgs([]string{"ask", "Ship it?", "--choices", "yes| not yet |", "--timeout", "5"})
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(opts.Words, []string{"Ship it?"}) {
		t.Fatal("assert failed: !rt.Equal(opts.Words, []string{\"Ship it?\"})")
	}
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Stdio = sys.NullStdio()
	v, err := lvBody(h, "ask", opts)
	if err != nil {
		t.Fatal(err)
	}
	body := lvFixture(v)
	if !(len(rulesRows(body, "choices")) == 2 && boardDisplay(body, "question", "") == "Ship it?") {
		t.Fatal("assert failed: !(len(rulesRows(body, \"choices\")) == 2 && boardDisplay(body, \"question\", \"\") == \"Ship it?\")")
	}
	v2, err := lvArgs([]string{"status", "s1", "done", "said \"ok\"", "twice"})
	if err != nil {
		t.Fatal(err)
	}
	v3, err := lvBody(h, "status", v2)
	if err != nil {
		t.Fatal(err)
	}
	status := lvFixture(v3)
	if boardDisplay(status, "note", "") != "said \"ok\" twice" {
		t.Fatal("assert failed: boardDisplay(status, \"note\", \"\") != \"said \\\"ok\\\" twice\"")
	}
	if rt.Try(lvArgs([]string{"say", "--evidnce"})).Err == nil {
		t.Fatal("assert failed: rt.Try(lvArgs([]string{\"say\", \"--evidnce\"})).Err == nil")
	}
	if rt.Try(lvArgs([]string{"proof", "--evidence"})).Err == nil {
		t.Fatal("assert failed: rt.Try(lvArgs([]string{\"proof\", \"--evidence\"})).Err == nil")
	}
	v4, err := lvArgs([]string{"ask", "--timeout", "0"})
	if err != nil {
		t.Fatal(err)
	}
	if rt.Try(lvSeconds(v4)).Err == nil {
		t.Fatal("assert failed: rt.Try(lvSeconds(v4)).Err == nil")
	}
}
