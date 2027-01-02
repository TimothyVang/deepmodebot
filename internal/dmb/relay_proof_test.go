package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_RelayProof_RelaySelfTestAcceptsReorderedMCPRepliesAndRejectsStaleOrIncompleteObservations(t *testing.T) {
	discovery := `{"jsonrpc":"2.0","id":1,"result":{"resultType":"result","protocolVersion":"2026-07-28"}}`
	observation := `{"jsonrpc":"2.0","id":2,"result":{"resultType":"result","isError":false,"content":[{"text":"{\"revision\":3,\"text\":\"Submitted: hello\"}"}]}}`
	if err := relayTestReplies(observation+"\r\n"+discovery+"\r\n", 3); err != nil {
		t.Fatal(err)
	}
	if rt.TryUnit(relayTestReplies(discovery+"\n"+observation, 4)).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(relayTestReplies(discovery + \"\\n\" + observation, 4)).Err == nil")
	}
	if rt.TryUnit(relayTestReplies(observation+"\n"+observation, 3)).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(relayTestReplies(observation + \"\\n\" + observation, 3)).Err == nil")
	}
	if rt.TryUnit(relayTestReplies(rt.Replace(discovery+"\n"+observation, "hello", "old"), 3)).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(relayTestReplies(rt.Replace(discovery + \"\\n\" + observation, \"hello\", \"old\"), 3)).Err == nil")
	}
}
