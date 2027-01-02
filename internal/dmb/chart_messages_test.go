package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_ChartMessages_StatechartTLCNestedAndInterruptedMessagesRetainInlinePrefixes(t *testing.T) {
	raw := `@!@!@STARTMSG 2111:1 @!@!@
Failure
reason: @!@!@STARTMSG 2179:2 @!@!@
zero
@!@!@ENDMSG 21`
	parts := chartMessages(raw)
	if !(len(parts) == 1 && parts[0].Text == "Failure") {
		t.Fatal("assert failed: !(len(parts) == 1 && parts[0].Text == \"Failure\")")
	}
	if chartPlainText(parts) != "Error: Failure\nreason: TLC Bug: zero\n" {
		t.Fatal("assert failed: chartPlainText(parts) != \"Error: Failure\\nreason: TLC Bug: zero\\n\"")
	}
	if chartPlainText(chartMessages(rt.Replace(raw, "\n", "\r\n"))) != chartPlainText(parts) {
		t.Fatal("assert failed: chartPlainText(chartMessages(rt.Replace(raw, \"\\n\", \"\\r\\n\"))) != chartPlainText(parts)")
	}
	if len(chartMessages("@!@!@STARTMSG 1000:1 @!@!@\n@!@!@STARTMSG 2132:0 @!@!@\n")) != 0 {
		t.Fatal("assert failed: len(chartMessages(\"@!@!@STARTMSG 1000:1 @!@!@\\n@!@!@STARTMSG 2132:0 @!@!@\\n\")) != 0")
	}
	if chartPlainText(chartMessages("a\n\nb\n")) != "a\n\nb\n" {
		t.Fatal("assert failed: chartPlainText(chartMessages(\"a\\n\\nb\\n\")) != \"a\\n\\nb\\n\"")
	}
}

func Test_ChartMessages_StatechartTLCStatesWarningsProgressAndFinalRuntime(t *testing.T) {
	raw := `@!@!@STARTMSG 2220:0 @!@!@
SANY
@!@!@ENDMSG 2220 @!@!@
Parsing
`
	raw += `@!@!@STARTMSG 2401:3 @!@!@
first
@!@!@ENDMSG 0 @!@!@
@!@!@STARTMSG 2154:3 @!@!@
last
@!@!@ENDMSG 0 @!@!@
`
	raw += `@!@!@STARTMSG 2217:4 @!@!@
1: <Next line 2>
x = 1

@!@!@ENDMSG 0 @!@!@
`
	raw += "@!@!@STARTMSG 2122:4 @!@!@\n1: Back to state: <Back>\n@!@!@ENDMSG 0 @!@!@\n"
	raw += `@!@!@STARTMSG 2200:0 @!@!@
progress
@!@!@ENDMSG 0 @!@!@
@!@!@STARTMSG 2199:0 @!@!@
stats
@!@!@ENDMSG 0 @!@!@
`
	raw += "@!@!@STARTMSG 2186:0 @!@!@\nFinished in 61000ms at (T)\n@!@!@ENDMSG 0 @!@!@\n"
	parts := chartMessages(raw)
	if rt.Or(chartActionOf(parts[4]), "") != "Next" {
		t.Fatal("assert failed: rt.Or(chartActionOf(parts[4]), \"\") != \"Next\"")
	}
	if rt.Or(chartActionOf(parts[5]), "") != "Back" {
		t.Fatal("assert failed: rt.Or(chartActionOf(parts[5]), \"\") != \"Back\"")
	}
	if chartStateBody(parts[4]) != "x = 1" {
		t.Fatal("assert failed: chartStateBody(parts[4]) != \"x = 1\"")
	}
	if chartPlainText(parts) != `Parsing
Warning: first
(Use the -nowarning option to disable this warning.)
Warning: last
State 1: <Next line 2>
x = 1

Back to state 1: <Back>
stats
Finished in 01min 01s at (T)
` {
		t.Fatal("assert failed: chartPlainText(parts) != `Parsing\nWarning: first\n(Use the -nowarning option to disable this warning.)\nWarning: last\nState 1: <Next line 2>\nx = 1\n\nBack to state 1: <Back>\nstats\nFinished in 01min 01s at (T)\n`")
	}
}

func Test_ChartMessages_StatechartRuntimeRespectsStrictTLCUnitBoundaries(t *testing.T) {
	if !(chartRuntime(60000) == "00s" && chartRuntime(60001) == "01min 00s") {
		t.Fatal("assert failed: !(chartRuntime(60000) == \"00s\" && chartRuntime(60001) == \"01min 00s\")")
	}
	if !(chartRuntime(3600000) == "00min 00s" && chartRuntime(3600001) == "01h 00min") {
		t.Fatal("assert failed: !(chartRuntime(3600000) == \"00min 00s\" && chartRuntime(3600001) == \"01h 00min\")")
	}
	if !(chartRuntime(86400000) == "00h 00min" && chartRuntime(86400001) == "1d 00h") {
		t.Fatal("assert failed: !(chartRuntime(86400000) == \"00h 00min\" && chartRuntime(86400001) == \"1d 00h\")")
	}
	if chartRuntime(366*86400000) != "1d 00h" {
		t.Fatal("assert failed: chartRuntime(366 * 86400000) != \"1d 00h\"")
	}
}
