package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_Direct_DirectProviderPreservesToolIdentityInMultiTurnHistory(t *testing.T) {
	call := DirectCall{
		ID:        "one",
		Name:      "read_file",
		Arguments: cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "path", B: cockpitStr("notes.txt")}}),
	}
	msg := directTurn("assistant", "", []DirectCall{call})
	rows := rulesRows(msg, "tool_calls")
	if !(len(rows) == 1 && boardDisplay(rows[0], "id", "") == "one") {
		t.Fatal("assert failed: !(len(rows) == 1 && boardDisplay(rows[0], \"id\", \"\") == \"one\")")
	}
	if len(directSpecs()) != 6 {
		t.Fatal("assert failed: len(directSpecs()) != 6")
	}
}
