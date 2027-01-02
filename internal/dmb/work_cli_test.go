package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_WorkCLI_WorkRefusesWhatItCannotUse(t *testing.T) {
	if workRefuses([]string{}) != "say who works with --model or --agent" {
		t.Fatal("assert failed: workRefuses([]string{}) != \"say who works with --model or --agent\"")
	}
	if !(workRefuses([]string{"--agent"}) == "--agent needs a value" && workRefuses([]string{"--agent", "--tries"}) == "--agent needs a value") {
		t.Fatal("assert failed: !(workRefuses([]string{\"--agent\"}) == \"--agent needs a value\" && workRefuses([]string{\"--agent\", \"--tries\"}) == \"--agent needs a value\")")
	}
	if !(workRefuses([]string{"--agent", " "}) == "--agent needs a command" && workRefuses([]string{"--fast"}) == "unexpected argument --fast") {
		t.Fatal("assert failed: !(workRefuses([]string{\"--agent\", \" \"}) == \"--agent needs a command\" && workRefuses([]string{\"--fast\"}) == \"unexpected argument --fast\")")
	}
	if workRefuses([]string{"--tries", "0"}) != "--tries needs a number from 1 to 1000" {
		t.Fatal("assert failed: workRefuses([]string{\"--tries\", \"0\"}) != \"--tries needs a number from 1 to 1000\"")
	}
	if workRefuses([]string{"--tokens", "1000001"}) != "--tokens needs a number from 1 to 1000000" {
		t.Fatal("assert failed: workRefuses([]string{\"--tokens\", \"1000001\"}) != \"--tokens needs a number from 1 to 1000000\"")
	}
	options, err := workOptions([]string{"--model", "a/b", "--agent", "claude -p", "--tokens", "2"})
	if err != nil {
		t.Fatal(err)
	}
	if !(options.Tokens == 2000 && len(options.Agents) == 2 && options.Agents[0].Model && !options.Agents[1].Model) {
		t.Fatal("assert failed: !(options.Tokens == 2000 && len(options.Agents) == 2 && options.Agents[0].Model && !options.Agents[1].Model)")
	}
}

func Test_WorkCLI_AUsageLimitAtTheEndOfTheLogIsFoundInAnyLetterCase(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	for _, word := range []string{"usage_limit_reached", "Usage Limit reached", "RATE LIMIT", "Quota exceeded", "model is at capacity"} {
		if err := h.Fs.WriteAtomic("/log", []byte(strings.Repeat("x", 5000)+"\n"+word+"\n")); err != nil {
			t.Fatal(err)
		}
		if !(workLimitReached(h, "/log") && workLastLine(h, "/log") == word) {
			t.Fatal("assert failed: !(workLimitReached(h, \"/log\") && workLastLine(h, \"/log\") == word)")
		}
	}
	for _, text := range []string{"the tests failed\n", "usage limit\n" + strings.Repeat("x", 2001), ""} {
		if err := h.Fs.WriteAtomic("/log", []byte(text)); err != nil {
			t.Fatal(err)
		}
		if workLimitReached(h, "/log") {
			t.Fatal("assert failed: workLimitReached(h, \"/log\")")
		}
	}
	if !(workLastLine(h, "/log") == "it said nothing" && workLastLine(h, "/none") == "it said nothing") {
		t.Fatal("assert failed: !(workLastLine(h, \"/log\") == \"it said nothing\" && workLastLine(h, \"/none\") == \"it said nothing\")")
	}
}
