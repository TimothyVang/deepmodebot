package dmb

import (
	"testing"
)

func Test_Compact_FailuresComeFirstAndRepeatsCountTowardOmittedLines(t *testing.T) {
	s := Summary{Selected: []string{}, Tail: []string{}, Count: 0}
	for _, line := range []string{"a", "b", "c", " ERROR ", "d", "e", "f", "g", "g", " ", "panic"} {
		recordLine(&s, line)
	}
	if render(s) != `ERROR
panic
... 2 lines omitted ...
b
c
d
e
f
g` {
		t.Fatal("assert failed: render(s) != `ERROR\npanic\n... 2 lines omitted ...\nb\nc\nd\ne\nf\ng`")
	}
}
