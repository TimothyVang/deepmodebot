package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_HookAgyTools_AGYDistinguishesMCPWritesEditsAndCommands(t *testing.T) {
	if agyKind("edit", false) != AgyKindOther {
		t.Fatal("assert failed: agyKind(\"edit\", false) != AgyKindOther")
	}
	if agyKind("mcp_a_ast_edit", true) != AgyKindWrite {
		t.Fatal("assert failed: agyKind(\"mcp_a_ast_edit\", true) != AgyKindWrite")
	}
	if agyKind("omp_edit", true) != AgyKindOmpEdit {
		t.Fatal("assert failed: agyKind(\"omp_edit\", true) != AgyKindOmpEdit")
	}
	if agyKind("omp_exec", true) != AgyKindShell {
		t.Fatal("assert failed: agyKind(\"omp_exec\", true) != AgyKindShell")
	}
	if agyKind("invoke_subagent", false) != AgyKindSpawn {
		t.Fatal("assert failed: agyKind(\"invoke_subagent\", false) != AgyKindSpawn")
	}
	input, err := jsonx.Parse(`{"Path":"one","paths":["one","artifact://a","three"],"input":"[two#ABC1]\nMV four\n+add"}`)
	if err != nil {
		t.Fatal(err)
	}
	paths, count := agyTargets(input, true, true)
	if !(rt.Equal(paths, []string{"one", "three", "two", "four"}) && count == 5) {
		t.Fatal("assert failed: !(rt.Equal(paths, []string{\"one\", \"three\", \"two\", \"four\"}) && count == 5)")
	}
	v, v2 := agyWritten(input, true)
	if (rt.Tuple2[int, string]{A: v, B: v2}) != (rt.Tuple2[int, string]{A: 1, B: "[two#ABC1]\nMV four\n+add"}) {
		t.Fatal("assert failed: (rt.Tuple2[int, string]{A: v, B: v2}) != (rt.Tuple2[int, string]{A: 1, B: \"[two#ABC1]\\nMV four\\n+add\"})")
	}
}

func Test_HookAgyTools_AGYCountsDirectReplacementOnceButChecksEverySuppliedTextSample(t *testing.T) {
	args, err := jsonx.Parse(`{"Content":"one\n","rewrite":"two","Edits":[{"Replacement":"three"}],"ReplacementChunks":[{"ReplacementContent":"four\nfive"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	v, v2 := agyWritten(args, false)
	if (rt.Tuple2[int, string]{A: v, B: v2}) != (rt.Tuple2[int, string]{A: 5, B: `one

two
three
four
five`}) {
		t.Fatal("assert failed: (rt.Tuple2[int, string]{A: v, B: v2}) != (rt.Tuple2[int, string]{A: 5, B: `one\n\ntwo\nthree\nfour\nfive`})")
	}
}

func Test_HookAgyTools_AGYWorkflowInspectionCapsTheFilePrefix(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	text := "abcdefgh"
	for len(text) < 66000 {
		text = text + text
	}
	if err := h.Fs.WriteText("/workflow", text); err != nil {
		t.Fatal(err)
	}
	v, err := agyPrefix(h, "/workflow")
	if err != nil {
		t.Fatal(err)
	}
	if len(v) != 65536 {
		t.Fatal("assert failed: len(v) != 65536")
	}
}
