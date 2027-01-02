package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_EvalCases_EvalCasesDistinguishExactAndExplicitSubstringExpectations(t *testing.T) {
	v, err := jsonx.Parse(`{"expected":" fixed "}`)
	if err != nil {
		t.Fatal(err)
	}
	exact, err := evalOracle("kv", v)
	if err != nil {
		t.Fatal(err)
	}
	if !(exact.Key == "exact" && evalMatches(exact, "fixed\n")) {
		t.Fatal("assert failed: !(exact.Key == \"exact\" && evalMatches(exact, \"fixed\\n\"))")
	}
	if !(!evalMatches(exact, "not fixed") && !evalMatches(exact, "Fixed")) {
		t.Fatal("assert failed: !(!evalMatches(exact, \"not fixed\") && !evalMatches(exact, \"Fixed\"))")
	}
	v2, err := jsonx.Parse(`{"contains":" fixed "}`)
	if err != nil {
		t.Fatal(err)
	}
	partial, err := evalOracle("", v2)
	if err != nil {
		t.Fatal(err)
	}
	if !(partial.Key == "contains" && evalMatches(partial, "not fixed yet") && !evalMatches(partial, "fixed")) {
		t.Fatal("assert failed: !(partial.Key == \"contains\" && evalMatches(partial, \"not fixed yet\") && !evalMatches(partial, \"fixed\"))")
	}
	v3, err := jsonx.Parse(`{"target":"ok"}`)
	if err != nil {
		t.Fatal(err)
	}
	target, err := evalOracle("contains", v3)
	if err != nil {
		t.Fatal(err)
	}
	if !evalMatches(target, "looks ok") {
		t.Fatal("assert failed: !evalMatches(target, \"looks ok\")")
	}
}

func Test_EvalCases_EvalCasesCompareJSONObjectsByKeyAndPreserveArrayAndNumberSemantics(t *testing.T) {
	v, err := jsonx.Parse(`{"output":{"a":1,"b":[2.0,true]}}`)
	if err != nil {
		t.Fatal(err)
	}
	oracle, err := evalOracle("json", v)
	if err != nil {
		t.Fatal(err)
	}
	if !evalMatches(oracle, `{"b":[2e0,true],"a":1}`) {
		t.Fatal("assert failed: !evalMatches(oracle, `{\"b\":[2e0,true],\"a\":1}`)")
	}
	if evalMatches(oracle, `{"a":1,"b":[true,2.0]}`) {
		t.Fatal("assert failed: evalMatches(oracle, `{\"a\":1,\"b\":[true,2.0]}`)")
	}
	if evalMatches(oracle, `{"a":1,"b":[2,true]}`) {
		t.Fatal("assert failed: evalMatches(oracle, `{\"a\":1,\"b\":[2,true]}`)")
	}
	if evalMatches(oracle, `{"a":1,"b":[2.0,true],"extra":true}`) {
		t.Fatal("assert failed: evalMatches(oracle, `{\"a\":1,\"b\":[2.0,true],\"extra\":true}`)")
	}
	if evalMatches(oracle, "not json") {
		t.Fatal("assert failed: evalMatches(oracle, \"not json\")")
	}
	v2, err := jsonx.Parse("{\"answer\":9007199254740993}")
	if err != nil {
		t.Fatal(err)
	}
	big, err := evalOracle("json", v2)
	if err != nil {
		t.Fatal(err)
	}
	if evalMatches(big, "9007199254740992") {
		t.Fatal("assert failed: evalMatches(big, \"9007199254740992\")")
	}
}

func Test_EvalCases_EvalCasesSeparateMissingExpectationsFromInvalidSpecifications(t *testing.T) {
	for _, raw := range []string{"null", "{}", "{\"expected\":null}", `{"expected":"  "}`} {
		v, err := jsonx.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		oracle, err := evalOracle("kv", v)
		if err != nil {
			t.Fatal(err)
		}
		if !(oracle.Key == "" && !evalMatches(oracle, "")) {
			t.Fatal("assert failed: !(oracle.Key == \"\" && !evalMatches(oracle, \"\"))")
		}
	}
	for _, item := range []rt.Tuple3[string, string, string]{rt.Tuple3[string, string, string]{A: "kv", B: "[]", C: "example outputs must be an object"}, rt.Tuple3[string, string, string]{A: "unknown", B: "{}", C: "unsupported dataset oracle: unknown"}, rt.Tuple3[string, string, string]{A: "json", B: `{"contains":"x"}`, C: "contains expectation conflicts with dataset oracle"}, rt.Tuple3[string, string, string]{A: "exact", B: `{"target":null,"answer":"x"}`, C: "example has multiple expectations"}, rt.Tuple3[string, string, string]{A: "kv", B: "{\"expected\":1}", C: "text oracle requires a string expectation"}} {
		outputs, err := jsonx.Parse(item.B)
		if err != nil {
			t.Fatal(err)
		}
		result := rt.Try(evalOracle(item.A, outputs))
		if result.Err == nil {
			if !false {
				t.Fatal("assert failed: !false")
			}
			continue
		}
		errValue := result.Err.(DbError)
		if errValue.Message != item.C {
			t.Fatal("assert failed: errValue.Message != item.C")
		}
	}
}

func Test_EvalCases_EvalCasesUseTheFirstNonemptyStringOrCompactJSONForPrompts(t *testing.T) {
	v, err := jsonx.Parse(`{"prompt":"","question":5,"input":" hello ","query":"later"}`)
	if err != nil {
		t.Fatal(err)
	}
	if evalPrompt(v) != " hello " {
		t.Fatal("assert failed: evalPrompt(v) != \" hello \"")
	}
	v2, err := jsonx.Parse(`{"z":0,"a":[true]}`)
	if err != nil {
		t.Fatal(err)
	}
	if evalPrompt(v2) != `{"a":[true],"z":0}` {
		t.Fatal("assert failed: evalPrompt(v2) != `{\"a\":[true],\"z\":0}`")
	}
	v3, err := jsonx.Parse("\"hello\"")
	if err != nil {
		t.Fatal(err)
	}
	if evalPrompt(v3) != "\"hello\"" {
		t.Fatal("assert failed: evalPrompt(v3) != \"\\\"hello\\\"\"")
	}
}
