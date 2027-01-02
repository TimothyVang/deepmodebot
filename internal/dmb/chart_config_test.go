package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_ChartConfig_ChartConfigRetainsSectionOrderRepeatedListsNestedConstantsAndLineNumbers(t *testing.T) {
	cfg, err := chartReadConfig("x.cfg", "(* outer\r(* inner *) *)\r\nCONSTANTS A!B(1,{}) = [M] {\"x\",{2,3}} C <- [M] D\nINVARIANT Foo \\* skip\nINVARIANTS Bar Baz\nCHECK_DEADLOCK FALSE")
	if err != nil {
		t.Fatal(err)
	}
	if len(rulesRows(cfg, "sections")) != 4 {
		t.Fatal("assert failed: len(rulesRows(cfg, \"sections\")) != 4")
	}
	v, ok := rulesRows(cfg, "sections")[0].Get("line")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v, cockpitNum(3)) {
		t.Fatal("assert failed: !rt.Equal(v, cockpitNum(3))")
	}
	if !rt.Equal(cockpitStrings(cfg, "invariants"), []string{"Foo", "Bar", "Baz"}) {
		t.Fatal("assert failed: !rt.Equal(cockpitStrings(cfg, \"invariants\"), []string{\"Foo\", \"Bar\", \"Baz\"})")
	}
	v2, ok2 := cfg.Get("checkDeadlock")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v2, jsonx.Bool(false)) {
		t.Fatal("assert failed: !rt.Equal(v2, jsonx.Bool(false))")
	}
}

func Test_ChartConfig_ChartConfigPrioritizesSyntaxErrorsBeforeNameValidation(t *testing.T) {
	result := rt.Try(chartReadConfig("x.cfg", "INVARIANT 1\nINIT Init\nINIT Init"))
	if result.Err == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	failure, ok := result.Err.(UsageError)
	if !ok {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if failure.Message != "TLC refuses the config x.cfg at line 3. The keyword INIT appeared twice." {
		t.Fatal("assert failed: failure.Message != \"TLC refuses the config x.cfg at line 3. The keyword INIT appeared twice.\"")
	}
	if rt.Try(chartReadConfig("x.cfg", "CONSTANT N = 2147483648")).Err == nil {
		t.Fatal("assert failed: rt.Try(chartReadConfig(\"x.cfg\", \"CONSTANT N = 2147483648\")).Err == nil")
	}
	if rt.Try(chartReadConfig("x.cfg", "INIT I\n(* open")).Err == nil {
		t.Fatal("assert failed: rt.Try(chartReadConfig(\"x.cfg\", \"INIT I\\n(* open\")).Err == nil")
	}
}
