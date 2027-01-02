package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
)

func Test_ChartIr_StatechartDefaultNamesDisplayTLCValuesInVariableOrder(t *testing.T) {
	vars, err := jsonx.Parse(`{"x":{"kind":"set","members":[2,true,"a\n"]},"f":{"kind":"function","printedAs":"record","keys":["field"],"values":[{"kind":"interval","lo":1,"hi":2}]}}`)
	if err != nil {
		t.Fatal(err)
	}
	if chartDefaultState(vars) != `x={2, TRUE, "a\n"} f=[field |-> 1..2]` {
		t.Fatal("assert failed: chartDefaultState(vars) != `x={2, TRUE, \"a\\n\"} f=[field |-> 1..2]`")
	}
	v, err := jsonx.Parse(`{"var":{"kind":"model","name":"Init"}}`)
	if err != nil {
		t.Fatal(err)
	}
	if chartDefaultState(v) != "Init" {
		t.Fatal("assert failed: chartDefaultState(v) != \"Init\"")
	}
	if chartByText("𐀀", "\ue000") != -1 {
		t.Fatal("assert failed: chartByText(\"𐀀\", \"\\ue000\") != -1")
	}
}
