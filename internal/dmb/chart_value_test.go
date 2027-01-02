package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_ChartValue_StatechartTLCValuesPreserveModelsTuplesSetsRecordsAndPairs(t *testing.T) {
	value, err := chartParseValue(`<< [ok |-> TRUE], {r1, -2}, (r1 :> "say \"hi\"" @@ r2 :> FALSE), -1..2 >>`)
	if err != nil {
		t.Fatal(err)
	}
	v, _ := value.Get("printedAs")
	if rt.Or(v.AsString(), "") != "tuple" {
		t.Fatal("assert failed: rt.Or(v.AsString(), \"\") != \"tuple\"")
	}
	values := rulesRows(value, "values")
	if len(values) != 4 {
		t.Fatal("assert failed: len(values) != 4")
	}
	if rt.Or(rulesRows(values[0], "keys")[0].AsString(), "") != "ok" {
		t.Fatal("assert failed: rt.Or(rulesRows(values[0], \"keys\")[0].AsString(), \"\") != \"ok\"")
	}
	v2, _ := rulesRows(values[1], "members")[0].Get("kind")
	if rt.Or(v2.AsString(), "") != "model" {
		t.Fatal("assert failed: rt.Or(v2.AsString(), \"\") != \"model\"")
	}
	if rt.Or(rulesRows(values[2], "values")[0].AsString(), "") != "say \"hi\"" {
		t.Fatal("assert failed: rt.Or(rulesRows(values[2], \"values\")[0].AsString(), \"\") != \"say \\\"hi\\\"\"")
	}
	v3, _ := values[3].Get("lo")
	if simJSON(v3) != "-1" {
		t.Fatal("assert failed: simJSON(v3) != \"-1\"")
	}
}

func Test_ChartValue_StatechartTLCRejectsIncompleteOrAmbiguousValues(t *testing.T) {
	for _, text := range []string{"<<1, 2", "<<1 2>>", "{1,}", "[1 |-> 2]", "[a |-> 1,]", "[,]", "(1 :> 2", "1..", "1..x", `"\q"`, "x y", "", "SUBSET {1}", "[S -> T]"} {
		if rt.Try(chartParseValue(text)).Err == nil {
			t.Fatal("assert failed: rt.Try(chartParseValue(text)).Err == nil")
		}
	}
}
