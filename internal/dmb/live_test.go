package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_Live_LivePromptAndHistoryPreserveRoleBoundariesAndArbitraryText(t *testing.T) {
	prompt := runPrompt("new", new(RunRoute{PromptPrefix: "  Hint\n"}))
	if prompt != "Hint\n\nnew" {
		t.Fatal("assert failed: prompt != \"Hint\\n\\nnew\"")
	}
	raw := liveValues(`{"messages":[{"role":"user","content":"old"}]}`, prompt, "\"}]\n")
	doc, err := jsonx.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	v, ok := doc.Get("messages")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if v.Len() != 3 {
		t.Fatal("assert failed: v.Len() != 3")
	}
}
