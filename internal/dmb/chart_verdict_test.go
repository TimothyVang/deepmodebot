package dmb

import (
	"testing"
)

func Test_ChartVerdict_TLCKeepsTheFirstViolationAndLargestDistinctCount(t *testing.T) {
	verdict := chartVerdict([]ChartMessage{ChartMessage{Code: 2191, Text: "4 states generated with 2 of them distinct"}, ChartMessage{Code: 2110, Text: "Invariant Sorted is violated.\nMore text"}, ChartMessage{Code: 2114}, ChartMessage{Code: 2199, Text: "9 distinct states found"}})
	if orderedJSON(verdict) != `{"broke":{"kind":"invariant","name":"Sorted"},"distinct":9,"initial":4}` {
		t.Fatal("assert failed: orderedJSON(verdict) != `{\"broke\":{\"kind\":\"invariant\",\"name\":\"Sorted\"},\"distinct\":9,\"initial\":4}`")
	}
}
