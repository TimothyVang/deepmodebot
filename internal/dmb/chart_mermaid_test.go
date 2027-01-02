package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
)

func Test_ChartMermaid_StatechartMermaidRedirectsOneSharedEntryThroughTheParent(t *testing.T) {
	input, err := jsonx.Parse(`{"regions":[{"states":[{"path":["A"],"start":true},{"path":["B","C"]},{"path":["B","D"]}],"steps":[{"from":["A"],"to":["B","C"],"label":"go"},{"from":["A"],"to":["B","D"],"label":"stay","when":"ready"}]}]}`)
	if err != nil {
		t.Fatal(err)
	}
	expected := []string{"stateDiagram-v2", "  s0: A", "  state \"B\" as s1 {", "    s2: C", "    s3: D", "    [*] --> s2: go", "    [*] --> s3: stay [ready]", "  }", "  [*] --> s0", "  s0 --> s1"}
	v, err := chartMermaid(input)
	if err != nil {
		t.Fatal(err)
	}
	if v != strings.Join(expected, "\n") {
		t.Fatal("assert failed: v != strings.Join(expected, \"\\n\")")
	}
}

func Test_ChartMermaid_StatechartMermaidLegendsAndConcurrentRegionIDs(t *testing.T) {
	input, err := jsonx.Parse(`{"title":"<start","colors":{"red":"pink"},"regions":[{"name":"One","states":[{"path":["x"],"lead":true,"group":"red","breaks":[{"rule":{"name":"Safe"},"always":true}]}]},{"name":"Two","states":[{"path":["x"],"repeats":true}]}],"paths":["Safe"],"loops":["Ready"]}`)
	if err != nil {
		t.Fatal(err)
	}
	out, err := chartMermaid(input)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out, `---
title: "ﬂ°°60¶ßstart"
---
stateDiagram-v2
  direction LR`) {
		t.Fatal("assert failed: !strings.HasPrefix(out, `---\ntitle: \"ﬂ°°60¶ßstart\"\n---\nstateDiagram-v2\n  direction LR`)")
	}
	if !strings.Contains(out, "    lg0: red\n    lg1: Breaks Safe\n    lg2: Path to the Safe bug\n    lg3: Repeats forever, so Ready breaks") {
		t.Fatal("assert failed: !strings.Contains(out, \"    lg0: red\\n    lg1: Breaks Safe\\n    lg2: Path to the Safe bug\\n    lg3: Repeats forever, so Ready breaks\")")
	}
	if !strings.Contains(out, `      s0: x
    }
    --
    state "Two" as r1 {
      s1: x`) {
		t.Fatal("assert failed: !strings.Contains(out, `      s0: x\n    }\n    --\n    state \"Two\" as r1 {\n      s1: x`)")
	}
	if !strings.HasSuffix(out, "  class s0 pink\n  class s0 breaks\n  class s0 bugPath\n  class s1 repeats") {
		t.Fatal("assert failed: !strings.HasSuffix(out, \"  class s0 pink\\n  class s0 breaks\\n  class s0 bugPath\\n  class s1 repeats\")")
	}
}
